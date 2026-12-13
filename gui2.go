// Abas "Loja" (mods e pacotes de varias plataformas) e "Conta" da interface grafica.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const rh2 = 44

type storeState struct {
	tab       int // 0 = Jogar, 1 = Loja, 2 = Conta
	kind, src int // kind: 0 mods, 1 pacotes | src: 0 Modrinth, 1 CurseForge, 2 Instalados, 3 Link
	query     string
	link      string
	results   []storeItem
	sel       int
	scroll    int
	busy      bool
	insts     []Instance
	instIdx   int
	newName   string
	newLoader string
	clientID  string
	cfKey     string
	devCode   string
	devURL    string
	loginBusy bool
	offline   bool
}

var s2 = storeState{sel: -1, instIdx: -1, newLoader: "fabric"}

var fieldOrder = []string{"nick", "search", "q", "link", "iname", "cid", "cfkey"}

var (
	pOpenClipboard    = user32.NewProc("OpenClipboard")
	pCloseClipboard   = user32.NewProc("CloseClipboard")
	pGetClipboardData = user32.NewProc("GetClipboardData")
	pGlobalLock       = kernel32.NewProc("GlobalLock")
	pGlobalUnlock     = kernel32.NewProc("GlobalUnlock")
)

func readTrim(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func initState2() {
	s2.insts = listInstances(g.dados)
	s2.clientID = readTrim(filepath.Join(g.dados, "client_id.txt"))
	s2.cfKey = readTrim(filepath.Join(g.dados, "curseforge_key.txt"))
	loadAccount(g.dados)
}

func trunc(s string) string {
	if len(s) > 70 {
		return s[:70] + "..."
	}
	return s
}

// ---------- campos de texto ----------

func fieldPtr(id string) *string {
	switch id {
	case "nick":
		return &g.nick
	case "search":
		return &g.search
	case "q":
		return &s2.query
	case "link":
		return &s2.link
	case "iname":
		return &s2.newName
	case "cid":
		return &s2.clientID
	case "cfkey":
		return &s2.cfKey
	}
	return nil
}

func fieldMax(id string) int {
	switch id {
	case "nick":
		return 16
	case "search", "iname":
		return 24
	case "link":
		return 400
	case "cfkey":
		return 120
	}
	return 40
}

func fieldOK(id string, ch rune) bool {
	alnum := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')
	switch id {
	case "nick":
		return alnum || ch == '_'
	case "iname":
		return alnum || ch == '_' || ch == '-'
	case "cid":
		return alnum || ch == '-'
	}
	return true
}

func clipboardText() string {
	r, _, _ := pOpenClipboard.Call(0)
	if r == 0 {
		return ""
	}
	defer pCloseClipboard.Call()
	h, _, _ := pGetClipboardData.Call(13) // CF_UNICODETEXT
	if h == 0 {
		return ""
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		return ""
	}
	defer pGlobalUnlock.Call(h)
	var u16 []uint16
	for i := 0; i < 2048; i++ {
		c := *(*uint16)(unsafe.Pointer(p + uintptr(i)*2))
		if c == 0 {
			break
		}
		u16 = append(u16, c)
	}
	return syscall.UTF16ToString(u16)
}

func pasteInto(id string) {
	p := fieldPtr(id)
	if p == nil {
		return
	}
	for _, r := range clipboardText() {
		if r < 32 {
			continue
		}
		if fieldOK(id, r) && len([]rune(*p)) < fieldMax(id) {
			*p += string(r)
		}
	}
	if id == "search" {
		g.scroll = 0
	}
}

func pasteButton(dc uintptr, r winRect, field string) {
	idx := 0
	for i, f := range fieldOrder {
		if f == field {
			idx = i
		}
	}
	rrect(dc, r, 8, cPanel2, cLine, true)
	drawText(dc, "Colar", r, cText, g.fS, dtCenter|dtVCenter|dtSingle)
	addHit(r, "paste", idx)
}

// onChar2 trata o teclado para todos os campos. Devolve true se havia um campo em foco.
func onChar2(ch rune) bool {
	id := g.focus
	p := fieldPtr(id)
	if p == nil {
		return false
	}
	switch {
	case ch == 8:
		r := []rune(*p)
		if len(r) > 0 {
			*p = string(r[:len(r)-1])
		}
	case ch == 13:
		g.focus = ""
		if id == "q" {
			startSearch()
		} else if id == "link" {
			storeAction()
		}
	case ch == 27:
		g.focus = ""
	case ch == 22: // Ctrl+V
		pasteInto(id)
	case ch >= 32 && ch != 127:
		if fieldOK(id, ch) && len([]rune(*p)) < fieldMax(id) {
			*p += string(ch)
		}
	}
	if id == "search" {
		g.scroll = 0
	}
	return true
}

// ---------- instancias ----------

func curInstance() *Instance {
	if s2.instIdx < 0 || s2.instIdx >= len(s2.insts) {
		return nil
	}
	c := s2.insts[s2.instIdx]
	return &c
}

func reloadInsts(name string) {
	if name == "" {
		if c := curInstance(); c != nil {
			name = c.Name
		}
	}
	s2.insts = listInstances(g.dados)
	s2.instIdx = -1
	for i, in := range s2.insts {
		if in.Name == name {
			s2.instIdx = i
		}
	}
}

func cycleInstance(d int) {
	n := len(s2.insts)
	s2.instIdx += d
	if s2.instIdx > n-1 {
		s2.instIdx = -1
	}
	if s2.instIdx < -1 {
		s2.instIdx = n - 1
	}
	if c := curInstance(); c != nil {
		selectVersion(c.Version)
	}
	s2.results, s2.sel, s2.scroll = nil, -1, 0
}

func createInstance() {
	name := cleanName(s2.newName)
	if name == "" {
		g.status = "Erro: digite um nome para a instancia."
		return
	}
	if findVer(g.vers, g.sel) == nil {
		g.status = "Erro: escolha uma versao na aba Jogar."
		return
	}
	for _, in := range s2.insts {
		if in.Name == name {
			g.status = "Erro: ja existe uma instancia com esse nome."
			return
		}
	}
	if err := saveInstance(g.dados, Instance{Name: name, Version: g.sel, Loader: s2.newLoader}); err != nil {
		g.status = "Erro: " + err.Error()
		return
	}
	reloadInsts(name)
	s2.newName = ""
	g.status = "Instancia criada: " + name
}

func instChooser(dc uintptr, r winRect) {
	rrect(dc, r, 8, cPanel2, cLine, true)
	label := "padrao (sem mods)"
	if in := curInstance(); in != nil {
		label = in.Name + "  " + in.Version
	}
	drawText(dc, label, winRect{r.L + 30, r.T, r.R - 30, r.B}, cText, g.fS, dtCenter|dtVCenter|dtSingle|dtEllips|dtNoPfx)
	l := winRect{r.L, r.T, r.L + 30, r.B}
	rr := winRect{r.R - 30, r.T, r.R, r.B}
	drawText(dc, "<", l, cAccent, g.fH, dtCenter|dtVCenter|dtSingle)
	drawText(dc, ">", rr, cAccent, g.fH, dtCenter|dtVCenter|dtSingle)
	addHit(l, "instprev", 0)
	addHit(rr, "instnext", 0)
}

func nickArea(dc uintptr) {
	if a := currentAccount(); a != nil && !s2.offline {
		drawText(dc, "CONTA MICROSOFT", R(428, 94, 300, 20), cMuted, g.fH, dtLeft|dtVCenter|dtSingle)
		r := R(428, 116, 316, 34)
		rrect(dc, r, 8, cPanel2, cGreen, true)
		drawText(dc, a.Name, R(440, 116, 292, 34), cText, g.fN, dtLeft|dtVCenter|dtSingle|dtEllips|dtNoPfx)
		return
	}
	drawText(dc, "NICK (OFFLINE)", R(428, 94, 300, 20), cMuted, g.fH, dtLeft|dtVCenter|dtSingle)
	inputBox(dc, R(428, 116, 316, 34), g.nick, "Seu nome no jogo", "nick")
}

func selectedLine() string {
	if in := curInstance(); in != nil {
		return "Instancia: " + in.Name + "  (" + in.Version + ")"
	}
	return "Selecionada:  " + g.sel
}

// ---------- loja: busca e instalacao ----------

func loadInstalled() {
	in := curInstance()
	if in == nil {
		s2.results = nil
		g.status = "Erro: escolha uma instancia (setas) para ver os mods."
		return
	}
	s2.results = listInstalled(g.dados, *in)
	s2.sel, s2.scroll = -1, 0
	g.status = fmt.Sprintf("%d mods instalados.", len(s2.results))
}

func startSearch() {
	if s2.busy {
		return
	}
	if s2.src == 2 {
		loadInstalled()
		return
	}
	if s2.src == 3 {
		return
	}
	q, kind, src, key := strings.TrimSpace(s2.query), s2.kind, s2.src, s2.cfKey
	game, loader := "", ""
	if kind == 0 {
		if in := curInstance(); in != nil {
			game, loader = in.Version, in.Loader
		}
	}
	if src == 1 && key == "" {
		g.status = "Erro: configure a chave do CurseForge na aba Conta."
		return
	}
	s2.busy = true
	g.status = "Buscando..."
	go func() {
		var items []storeItem
		var err error
		if src == 0 {
			items, err = searchModrinth(q, kind, game, loader)
		} else {
			items, err = searchCurseForge(key, q, kind, game, loader)
		}
		g.mu.Lock()
		s2.busy = false
		if err != nil {
			g.status = "Erro: " + trunc(err.Error())
			g.logs = append(g.logs, "ERRO: "+err.Error())
		} else {
			s2.results, s2.sel, s2.scroll = items, -1, 0
			g.status = fmt.Sprintf("%d resultados.", len(items))
		}
		g.mu.Unlock()
		refresh()
	}()
}

func finishStore(err error, packName string) {
	g.mu.Lock()
	s2.busy = false
	g.prog, g.progMax = 0, 0
	if err != nil {
		g.logs = append(g.logs, "ERRO: "+err.Error())
		g.status = "Erro: " + trunc(err.Error())
	} else {
		g.status = "Concluido."
		reloadInsts(packName)
	}
	g.mu.Unlock()
	refresh()
}

func storeAction() {
	if s2.busy {
		return
	}
	in := curInstance()
	dados, key := g.dados, s2.cfKey
	if s2.src == 3 {
		link := strings.TrimSpace(s2.link)
		if link == "" {
			g.status = "Erro: cole um link primeiro."
			return
		}
		s2.busy = true
		g.status = "Baixando..."
		go func() {
			finishStore(installURL(dados, link, in, key), "")
		}()
		return
	}
	if s2.sel < 0 || s2.sel >= len(s2.results) {
		g.status = "Erro: escolha um item da lista."
		return
	}
	it := s2.results[s2.sel]
	if s2.src == 2 {
		if in == nil {
			return
		}
		os.Remove(filepath.Join(instDir(dados, in.Name), "mods", filepath.Base(it.ID)))
		s2.results, s2.sel = listInstalled(dados, *in), -1
		g.status = "Removido: " + it.ID
		return
	}
	if it.Kind == 0 && in == nil {
		g.status = "Erro: crie ou escolha uma instancia antes de instalar mods."
		return
	}
	if it.Src == "curseforge" && key == "" {
		g.status = "Erro: configure a chave do CurseForge na aba Conta."
		return
	}
	s2.busy = true
	g.status = "Instalando " + it.Title + "..."
	packName := ""
	if it.Kind == 1 {
		packName = cleanName(it.Title)
	}
	go func() {
		finishStore(doInstall(dados, it, in, key), packName)
	}()
}

// ---------- conta ----------

func startLogin() {
	if s2.loginBusy {
		return
	}
	cid := strings.TrimSpace(s2.clientID)
	if cid == "" {
		g.status = "Erro: informe o Client ID do Azure."
		return
	}
	os.WriteFile(filepath.Join(g.dados, "client_id.txt"), []byte(cid), 0600)
	s2.loginBusy = true
	g.status = "Pedindo o codigo de login..."
	dados := g.dados
	go func() {
		err := deviceLogin(dados, cid, func(code, url string) {
			g.mu.Lock()
			s2.devCode, s2.devURL = code, url
			g.status = "Digite o codigo em " + url
			g.mu.Unlock()
			refresh()
			openBrowser(url)
		})
		g.mu.Lock()
		s2.loginBusy = false
		s2.devCode = ""
		if err != nil {
			g.logs = append(g.logs, "ERRO: "+err.Error())
			g.status = "Erro: " + trunc(err.Error())
		} else if a := currentAccount(); a != nil {
			g.status = "Conectado como " + a.Name
		}
		g.mu.Unlock()
		refresh()
	}()
}

// ---------- entrada do mouse ----------

func clampScroll2() {
	m := len(s2.results)*rh2 - (listH - 8)
	if m < 0 {
		m = 0
	}
	if s2.scroll > m {
		s2.scroll = m
	}
	if s2.scroll < 0 {
		s2.scroll = 0
	}
}

func setScroll2FromY(y int) {
	f := y - (listY + 4)
	vh := listH - 8
	if f < 0 {
		f = 0
	}
	if f > vh {
		f = vh
	}
	m := len(s2.results)*rh2 - vh
	if m < 0 {
		m = 0
	}
	s2.scroll = f * m / vh
	clampScroll2()
}

func onDown2(hwnd uintptr, h *hit, x, y int) bool {
	if fieldPtr(h.id) != nil {
		g.focus = h.id
		g.caret = true
		return true
	}
	switch h.id {
	case "tab":
		s2.tab = h.n
	case "instprev":
		cycleInstance(-1)
	case "instnext":
		cycleInstance(1)
	case "stype":
		s2.kind = h.n
		if s2.kind == 1 && s2.src == 2 {
			s2.src = 0
		}
		s2.results, s2.sel, s2.scroll = nil, -1, 0
	case "ssrc":
		if h.n == 2 && s2.kind == 1 {
			g.status = "Erro: 'Instalados' so existe para mods."
			return true
		}
		s2.src = h.n
		s2.results, s2.sel, s2.scroll = nil, -1, 0
		if h.n == 2 {
			loadInstalled()
		}
	case "sbuscar":
		startSearch()
	case "slinkgo", "sinstall":
		storeAction()
	case "sloader":
		s2.newLoader = []string{"fabric", "quilt"}[h.n]
	case "screate":
		createInstance()
	case "row2":
		g.mode, g.pressIdx, g.startY, g.startScr = "list2", h.n, y, s2.scroll
	case "list2bg":
		g.mode, g.startY, g.startScr = "list2", y, s2.scroll
	case "sbar2":
		g.mode = "sbar2"
		setScroll2FromY(y)
	case "paste":
		g.focus = fieldOrder[h.n]
		g.caret = true
		pasteInto(g.focus)
	case "login":
		startLogin()
	case "logincancel":
		setLoginCancelled(true)
	case "logout":
		logoutAccount(g.dados)
		g.status = "Conta desconectada."
	case "offline":
		s2.offline = !s2.offline
	case "savekeys":
		os.WriteFile(filepath.Join(g.dados, "curseforge_key.txt"), []byte(strings.TrimSpace(s2.cfKey)), 0600)
		os.WriteFile(filepath.Join(g.dados, "client_id.txt"), []byte(strings.TrimSpace(s2.clientID)), 0600)
		g.status = "Chaves salvas."
	default:
		return false
	}
	return true
}

func onMove2(x, y int) bool {
	switch g.mode {
	case "list2":
		dy := y - g.startY
		if dy > 6 || dy < -6 {
			g.moved = true
		}
		if g.moved {
			s2.scroll = g.startScr - dy
			clampScroll2()
		}
		return true
	case "sbar2":
		setScroll2FromY(y)
		return true
	}
	return false
}

func onUp2() {
	if g.mode == "list2" && !g.moved && g.pressIdx >= 0 && g.pressIdx < len(s2.results) {
		s2.sel = g.pressIdx
	}
}

// ---------- pintura ----------

func heading(dc uintptr, s string, x, y int) {
	drawText(dc, s, R(x, y, 320, 20), cMuted, g.fH, dtLeft|dtVCenter|dtSingle)
}

func progressArea(dc uintptr) {
	rrect(dc, R(428, 452, 316, 8), 4, cPanel2, 0, false)
	if g.progMax > 0 {
		w := 316 * g.prog / g.progMax
		if w > 316 {
			w = 316
		}
		if w >= 8 {
			rrect(dc, R(428, 452, w, 8), 4, cGreen, 0, false)
		}
	}
	scol := cMuted
	if strings.HasPrefix(g.status, "Erro") {
		scol = cRed
	}
	drawText(dc, g.status, R(428, 462, 316, 20), scol, g.fS, dtLeft|dtVCenter|dtSingle|dtEllips|dtNoPfx)
}

func drawStoreList(dc uintptr) {
	listR := R(listX, listY, listW, listH)
	rrect(dc, listR, 10, cPanel2, 0, false)
	addHit(listR, "list2bg", 0)
	items := s2.results
	viewTop := listY + 4
	viewH := listH - 8
	clampScroll2()
	cl, cw := listX+4, listW-8-16
	pIntersectClipRect.Call(dc, u(cl), u(viewTop), u(cl+cw), u(viewTop+viewH))
	if len(items) == 0 {
		msg := "Nenhum resultado. Digite algo e toque em Buscar (vazio mostra os mais baixados)."
		if s2.src == 3 {
			msg = "Cole um link direto: .jar (vai para a instancia), .mrpack (Modrinth) ou .zip (CurseForge)."
		}
		drawText(dc, msg, R(cl+10, viewTop+10, cw-20, viewH-20), cMuted, g.fS, dtLeft|dtWord)
	}
	for i := s2.scroll / rh2; i < len(items); i++ {
		y := viewTop + i*rh2 - s2.scroll
		if y >= viewTop+viewH {
			break
		}
		it := items[i]
		if i == s2.sel {
			rrect(dc, R(cl, y, cw, rh2-4), 7, cAccent, 0, false)
		}
		scol := cMuted
		if i == s2.sel {
			scol = cWhite
		}
		drawText(dc, it.Title, R(cl+10, y+2, cw-20, 20), cText, g.fN, dtLeft|dtVCenter|dtSingle|dtEllips|dtNoPfx)
		drawText(dc, it.Sub, R(cl+10, y+22, cw-20, 16), scol, g.fS, dtLeft|dtVCenter|dtSingle|dtEllips|dtNoPfx)
		top, bot := y, y+rh2-4
		if top < viewTop {
			top = viewTop
		}
		if bot > viewTop+viewH {
			bot = viewTop + viewH
		}
		if bot > top {
			addHit(winRect{int32(cl), int32(top), int32(cl + cw), int32(bot)}, "row2", i)
		}
	}
	pSelectClipRgn.Call(dc, 0)
	content := len(items) * rh2
	if content > viewH {
		trackX := listX + listW - 12
		rrect(dc, R(trackX, viewTop, 6, viewH), 3, cPanel, 0, false)
		th := viewH * viewH / content
		if th < 28 {
			th = 28
		}
		ty := viewTop
		if ms := content - viewH; ms > 0 {
			ty = viewTop + s2.scroll*(viewH-th)/ms
		}
		rrect(dc, R(trackX, ty, 6, th), 3, cMuted, 0, false)
		addHit(R(trackX-8, viewTop, 22, viewH), "sbar2", 0)
	}
}

func paintStore(dc uintptr) {
	// ===== esquerda: busca =====
	rrect(dc, R(24, 84, 376, 400), 14, cPanel, 0, false)
	heading(dc, "BUSCAR", 36, 92)
	chip(dc, R(36, 114, 70, 28), "Mods", s2.kind == 0, "stype", 0)
	chip(dc, R(112, 114, 82, 28), "Pacotes", s2.kind == 1, "stype", 1)
	srcs := []string{"Modrinth", "CurseForge", "Instalados", "Link"}
	sw := []int{78, 92, 84, 52}
	x := 36
	for i, s := range srcs {
		chip(dc, R(x, 148, sw[i], 28), s, s2.src == i, "ssrc", i)
		x += sw[i] + 8
	}
	if s2.src == 3 {
		inputBox(dc, R(36, 184, 232, 32), s2.link, "Cole o link aqui", "link")
		pasteButton(dc, R(274, 184, 52, 32), "link")
		ghostButton(dc, R(332, 184, 56, 32), "Baixar", "slinkgo")
	} else {
		inputBox(dc, R(36, 184, 280, 32), s2.query, "Nome do mod ou pacote", "q")
		ghostButton(dc, R(324, 184, 64, 32), "Buscar", "sbuscar")
	}
	drawStoreList(dc)
	sel := ""
	if s2.sel >= 0 && s2.sel < len(s2.results) {
		sel = s2.results[s2.sel].Title
	}
	drawText(dc, sel, R(36, 440, 352, 30), cText, g.fH, dtLeft|dtVCenter|dtSingle|dtEllips|dtNoPfx)

	// ===== direita: instancia e acao =====
	rrect(dc, R(416, 84, 340, 400), 14, cPanel, 0, false)
	heading(dc, "INSTANCIA", 428, 92)
	instChooser(dc, R(428, 114, 316, 32))
	info := "Nenhuma instancia selecionada (use as setas ou crie uma)."
	if in := curInstance(); in != nil {
		ld := in.Loader
		if ld == "" {
			ld = "sem loader"
		}
		info = fmt.Sprintf("Versao %s  |  %s  |  %d mods", in.Version, ld, len(listInstalled(g.dados, *in)))
	}
	drawText(dc, info, R(428, 150, 316, 18), cMuted, g.fS, dtLeft|dtVCenter|dtSingle|dtEllips|dtNoPfx)

	heading(dc, "NOVA INSTANCIA", 428, 176)
	inputBox(dc, R(428, 198, 316, 32), s2.newName, "Nome (ex: MeuSurvival)", "iname")
	chip(dc, R(428, 238, 80, 26), "Fabric", s2.newLoader == "fabric", "sloader", 0)
	chip(dc, R(514, 238, 80, 26), "Quilt", s2.newLoader == "quilt", "sloader", 1)
	ghostButton(dc, R(428, 270, 316, 30), "Criar com a versao "+g.sel, "screate")

	if s2.sel >= 0 && s2.sel < len(s2.results) {
		it := s2.results[s2.sel]
		drawText(dc, it.Desc, R(428, 310, 316, 70), cMuted, g.fS, dtLeft|dtWord|dtEllips)
	}

	b := R(428, 392, 316, 48)
	label, col := "INSTALAR NA INSTANCIA", cGreen
	switch {
	case s2.src == 3:
		label = "BAIXAR LINK"
	case s2.src == 2:
		label, col = "REMOVER SELECIONADO", cRed
	case s2.kind == 1:
		label = "INSTALAR PACOTE"
	}
	if s2.busy {
		rrect(dc, b, 12, cPanel2, 0, false)
		drawText(dc, "TRABALHANDO...", b, cMuted, g.fH, dtCenter|dtVCenter|dtSingle)
	} else {
		rrect(dc, b, 12, col, 0, false)
		drawText(dc, label, b, cWhite, g.fH, dtCenter|dtVCenter|dtSingle)
		addHit(b, "sinstall", 0)
	}
	progressArea(dc)
}

func paintAccount(dc uintptr) {
	// ===== esquerda: login =====
	rrect(dc, R(24, 84, 376, 400), 14, cPanel, 0, false)
	heading(dc, "CONTA MICROSOFT", 36, 92)
	box := R(36, 116, 352, 64)
	rrect(dc, box, 10, cPanel2, 0, false)
	a := currentAccount()
	if a != nil {
		drawText(dc, a.Name, R(50, 122, 330, 24), cText, g.fH, dtLeft|dtVCenter|dtSingle|dtEllips|dtNoPfx)
		drawText(dc, "UUID "+a.UUID, R(50, 148, 330, 20), cMuted, g.fS, dtLeft|dtVCenter|dtSingle|dtEllips|dtNoPfx)
		ghostButton(dc, R(36, 190, 170, 30), "Sair da conta", "logout")
		checkbox(dc, 36, 234, "Jogar offline (ignorar a conta)", s2.offline, "offline")
	} else {
		drawText(dc, "Nao conectado. Voce joga offline com o nick escolhido na aba Jogar.", R(50, 122, 330, 48), cMuted, g.fS, dtLeft|dtWord)
	}
	heading(dc, "CLIENT ID DO AZURE", 36, 268)
	inputBox(dc, R(36, 290, 290, 32), s2.clientID, "00000000-0000-0000-0000-000000000000", "cid")
	pasteButton(dc, R(332, 290, 56, 32), "cid")
	lb := R(36, 332, 352, 44)
	if s2.loginBusy {
		rrect(dc, lb, 12, cRed, 0, false)
		drawText(dc, "CANCELAR LOGIN", lb, cWhite, g.fH, dtCenter|dtVCenter|dtSingle)
		addHit(lb, "logincancel", 0)
	} else {
		rrect(dc, lb, 12, cGreen, 0, false)
		drawText(dc, "ENTRAR COM MICROSOFT", lb, cWhite, g.fH, dtCenter|dtVCenter|dtSingle)
		addHit(lb, "login", 0)
	}
	if s2.devCode != "" {
		drawText(dc, "Abra "+s2.devURL+" e digite o codigo:", R(36, 384, 352, 20), cMuted, g.fS, dtCenter|dtVCenter|dtSingle)
		cb := R(36, 408, 352, 58)
		rrect(dc, cb, 12, cPanel2, cAccent, true)
		drawText(dc, s2.devCode, cb, cText, g.fTitle, dtCenter|dtVCenter|dtSingle)
	}

	// ===== direita: CurseForge e ajuda =====
	rrect(dc, R(416, 84, 340, 400), 14, cPanel, 0, false)
	heading(dc, "CHAVE DO CURSEFORGE (OPCIONAL)", 428, 92)
	inputBox(dc, R(428, 116, 316, 32), s2.cfKey, "Cole a chave da API", "cfkey")
	pasteButton(dc, R(428, 156, 80, 28), "cfkey")
	ghostButton(dc, R(516, 156, 228, 28), "Salvar chaves", "savekeys")
	help := "Chave do CurseForge: gratis, crie em console.curseforge.com. Sem ela voce usa a Modrinth e links diretos.\n\n" +
		"Login Microsoft: o Client ID e de um app seu em portal.azure.com (conta pessoal, 'allow public client flows' ligado). " +
		"A Mojang precisa aprovar esse app em aka.ms/mce-reviewappid; antes disso o login falha com 'nao aprovado'. " +
		"Nao use o Client ID de outro launcher.\n\nSeus dados ficam so neste computador (pasta dados)."
	drawText(dc, help, R(428, 198, 316, 250), cMuted, g.fS, dtLeft|dtWord)
	progressArea(dc)
}
