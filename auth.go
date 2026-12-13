// Login com conta Microsoft (Minecraft Java) pelo fluxo "device code":
// o launcher mostra um codigo, voce digita em microsoft.com/link e pronto.
//
// IMPORTANTE: a Microsoft/Mojang exige um Client ID (Azure) APROVADO para servicos do Minecraft.
// Registre um app em portal.azure.com e peca a aprovacao em https://aka.ms/mce-reviewappid.
// Nao use o Client ID de outro launcher.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Account struct {
	Name     string `json:"name"`
	UUID     string `json:"uuid"`
	Token    string `json:"token"`
	Expires  int64  `json:"expires"`
	Refresh  string `json:"refresh"`
	ClientID string `json:"client_id"`
}

var (
	account        *Account
	accountOffline bool
	accMu          sync.Mutex
	loginCancelled bool
)

// authClient SEMPRE verifica o certificado TLS (nada de modo inseguro para senhas/tokens).
var authClient = &http.Client{Timeout: 60 * time.Second}

const msTokenURL = "https://login.microsoftonline.com/consumers/oauth2/v2.0/token"
const msScope = "XboxLive.signin offline_access"

// doReq faz uma requisicao HTTP com prazo de inatividade e devolve corpo + status.
func doReq(method, url, ctype string, body []byte, hdr map[string]string, cl *http.Client) ([]byte, int, error) {
	ctx, t, done := idleCtx()
	defer done()
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", "MiniLauncher/2.0 (launcher leve)")
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := cl.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(&idleReader{resp.Body, t})
	return b, resp.StatusCode, err
}

func postJSONAuth(url string, payload interface{}, hdr map[string]string) (M, int, error) {
	body, _ := json.Marshal(payload)
	b, st, err := doReq("POST", url, "application/json", body, hdr, authClient)
	if err != nil {
		return nil, 0, err
	}
	var m M
	json.Unmarshal(b, &m)
	return m, st, nil
}

func postFormAuth(url string, vals neturl.Values) (M, int, error) {
	b, st, err := doReq("POST", url, "application/x-www-form-urlencoded", []byte(vals.Encode()), nil, authClient)
	if err != nil {
		return nil, 0, err
	}
	var m M
	json.Unmarshal(b, &m)
	return m, st, nil
}

func firstM(v interface{}) M {
	l := asL(v)
	if len(l) == 0 {
		return nil
	}
	return asM(l[0])
}

func xstsError(code int64) string {
	switch code {
	case 2148916233:
		return "esta conta Microsoft nao tem perfil Xbox (entre uma vez em minecraft.net para criar)"
	case 2148916235:
		return "o Xbox Live nao esta disponivel no pais desta conta"
	case 2148916236, 2148916237:
		return "esta conta precisa de verificacao de idade/adulto no Xbox"
	case 2148916238:
		return "conta de menor de idade: precisa ser adicionada a uma Familia Microsoft"
	}
	return fmt.Sprintf("erro XSTS %d", code)
}

// mcLogin troca o token da Microsoft por um token do Minecraft e le o perfil.
func mcLogin(msToken string) (name, uuid, mcToken string, exp int64, err error) {
	hdr := map[string]string{"Accept": "application/json"}

	xbl, st, e := postJSONAuth("https://user.auth.xboxlive.com/user/authenticate", M{
		"Properties":   M{"AuthMethod": "RPS", "SiteName": "user.auth.xboxlive.com", "RpsTicket": "d=" + msToken},
		"RelyingParty": "http://auth.xboxlive.com",
		"TokenType":    "JWT",
	}, hdr)
	if e != nil {
		return "", "", "", 0, e
	}
	if st != 200 {
		return "", "", "", 0, fmt.Errorf("Xbox Live recusou o login (HTTP %d)", st)
	}
	xblTok := asS(xbl["Token"])

	xsts, st, e := postJSONAuth("https://xsts.auth.xboxlive.com/xsts/authorize", M{
		"Properties":   M{"SandboxId": "RETAIL", "UserTokens": []string{xblTok}},
		"RelyingParty": "rp://api.minecraftservices.com/",
		"TokenType":    "JWT",
	}, hdr)
	if e != nil {
		return "", "", "", 0, e
	}
	if st != 200 {
		return "", "", "", 0, errors.New(xstsError(asN(xsts["XErr"])))
	}
	xstsTok := asS(xsts["Token"])
	uhs := asS(firstM(asM(xsts["DisplayClaims"])["xui"])["uhs"])

	mc, st, e := postJSONAuth("https://api.minecraftservices.com/authentication/login_with_xbox", M{
		"identityToken": "XBL3.0 x=" + uhs + ";" + xstsTok,
	}, hdr)
	if e != nil {
		return "", "", "", 0, e
	}
	if st == 403 {
		return "", "", "", 0, errors.New("o Client ID ainda nao foi aprovado pela Mojang (peca em aka.ms/mce-reviewappid)")
	}
	if st != 200 {
		return "", "", "", 0, fmt.Errorf("Minecraft recusou o login (HTTP %d)", st)
	}
	mcToken = asS(mc["access_token"])
	exp = time.Now().Unix() + asN(mc["expires_in"])

	b, st, e := doReq("GET", "https://api.minecraftservices.com/minecraft/profile", "", nil,
		map[string]string{"Authorization": "Bearer " + mcToken, "Accept": "application/json"}, authClient)
	if e != nil {
		return "", "", "", 0, e
	}
	if st == 404 {
		return "", "", "", 0, errors.New("esta conta nao tem o Minecraft Java Edition")
	}
	if st != 200 {
		return "", "", "", 0, fmt.Errorf("nao consegui ler o perfil (HTTP %d)", st)
	}
	var prof M
	json.Unmarshal(b, &prof)
	return asS(prof["name"]), asS(prof["id"]), mcToken, exp, nil
}

func accountPath(dados string) string { return filepath.Join(dados, "conta.json") }

func loadAccount(dados string) {
	b, err := os.ReadFile(accountPath(dados))
	if err != nil {
		return
	}
	var a Account
	if json.Unmarshal(b, &a) == nil && a.Refresh != "" {
		accMu.Lock()
		account = &a
		accMu.Unlock()
	}
}

func saveAccount(dados string) {
	accMu.Lock()
	defer accMu.Unlock()
	if account == nil {
		os.Remove(accountPath(dados))
		return
	}
	if b, err := json.Marshal(account); err == nil {
		os.WriteFile(accountPath(dados), b, 0600)
	}
}

func logoutAccount(dados string) {
	accMu.Lock()
	account = nil
	accMu.Unlock()
	saveAccount(dados)
}

func currentAccount() *Account {
	accMu.Lock()
	defer accMu.Unlock()
	if account == nil {
		return nil
	}
	c := *account
	return &c
}

func finishAccount(dados, clientID, msToken, refresh string) error {
	name, uuid, tok, exp, err := mcLogin(msToken)
	if err != nil {
		return err
	}
	accMu.Lock()
	account = &Account{Name: name, UUID: uuid, Token: tok, Expires: exp, Refresh: refresh, ClientID: clientID}
	accMu.Unlock()
	saveAccount(dados)
	return nil
}

func refreshAccount(dados string) error {
	a := currentAccount()
	if a == nil {
		return errors.New("sem conta")
	}
	m, st, err := postFormAuth(msTokenURL, neturl.Values{
		"client_id":     {a.ClientID},
		"grant_type":    {"refresh_token"},
		"refresh_token": {a.Refresh},
		"scope":         {msScope},
	})
	if err != nil {
		return err
	}
	if st != 200 {
		return fmt.Errorf("a Microsoft recusou renovar o login: %s", asS(m["error_description"]))
	}
	rt := asS(m["refresh_token"])
	if rt == "" {
		rt = a.Refresh
	}
	return finishAccount(dados, a.ClientID, asS(m["access_token"]), rt)
}

// activeAccount devolve a conta a usar no jogo (renovando o token se preciso) ou nil para modo offline.
func activeAccount(dados string) (*Account, error) {
	a := currentAccount()
	if a == nil || accountOffline {
		return nil, nil
	}
	if time.Now().Unix() < a.Expires-120 {
		return a, nil
	}
	fmt.Println("Renovando o login da conta Microsoft...")
	if err := refreshAccount(dados); err != nil {
		return nil, fmt.Errorf("a sessao Microsoft expirou; entre de novo na aba Conta (%v)", err)
	}
	return currentAccount(), nil
}

func setLoginCancelled(v bool) {
	accMu.Lock()
	loginCancelled = v
	accMu.Unlock()
}

func isLoginCancelled() bool {
	accMu.Lock()
	defer accMu.Unlock()
	return loginCancelled
}

func openBrowser(url string) {
	go func() {
		exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	}()
}

// deviceLogin faz o login completo. show() recebe o codigo e o endereco para o usuario.
func deviceLogin(dados, clientID string, show func(code, url string)) error {
	setLoginCancelled(false)
	dc, st, err := postFormAuth("https://login.microsoftonline.com/consumers/oauth2/v2.0/devicecode",
		neturl.Values{"client_id": {clientID}, "scope": {msScope}})
	if err != nil {
		return err
	}
	if st != 200 {
		return fmt.Errorf("a Microsoft recusou o Client ID: %s", asS(dc["error_description"]))
	}
	code, vurl := asS(dc["user_code"]), asS(dc["verification_uri"])
	interval := int(asN(dc["interval"]))
	if interval < 2 {
		interval = 5
	}
	expires := int(asN(dc["expires_in"]))
	if expires <= 0 {
		expires = 900
	}
	show(code, vurl)
	deadline := time.Now().Add(time.Duration(expires) * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(time.Duration(interval) * time.Second)
		if isLoginCancelled() {
			return errors.New("login cancelado")
		}
		tm, st, err := postFormAuth(msTokenURL, neturl.Values{
			"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
			"client_id":   {clientID},
			"device_code": {asS(dc["device_code"])},
		})
		if err != nil {
			return err
		}
		if st == 200 {
			return finishAccount(dados, clientID, asS(tm["access_token"]), asS(tm["refresh_token"]))
		}
		switch asS(tm["error"]) {
		case "authorization_pending":
			continue
		case "slow_down":
			interval += 5
		default:
			return fmt.Errorf("login recusado: %s", strings.TrimSpace(asS(tm["error_description"])))
		}
	}
	return errors.New("o codigo expirou; tente de novo")
}
