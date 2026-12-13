// Instancias (pastas de jogo com versao + loader), mods e pacotes de varias plataformas.
package main

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	neturl "net/url"
	"os"
	pathpkg "path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ---------- loader/instancia atuais (definidos pela interface antes de jogar) ----------

var curInst *Instance

var modrinthLoaders = `["fabric","legacy-fabric"]`

var quiltDefs = []loaderDef{
	{"quilt", "https://meta.quiltmc.org/v3", "https://maven.quiltmc.org/repository/release/"},
}

func setLoaders(name string) {
	if name == "quilt" {
		modrinthLoaders = `["quilt","fabric"]`
	} else {
		modrinthLoaders = `["fabric","legacy-fabric"]`
	}
}

// ---------- instancias ----------

type Instance struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Loader  string `json:"loader"` // "fabric", "quilt" ou "" (sem loader)
	Pack    string `json:"pack,omitempty"`
}

func instRoot(dados string) string { return filepath.Join(dados, "instancias") }

func instDir(dados, name string) string { return filepath.Join(instRoot(dados), name) }

func cleanName(s string) string {
	var b []rune
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b = append(b, r)
		case r == ' ':
			b = append(b, '_')
		}
	}
	if len(b) > 24 {
		b = b[:24]
	}
	return string(b)
}

func listInstances(dados string) []Instance {
	var out []Instance
	ents, err := os.ReadDir(instRoot(dados))
	if err != nil {
		return out
	}
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(instRoot(dados), e.Name(), "instance.json"))
		if err != nil {
			continue
		}
		var in Instance
		if json.Unmarshal(b, &in) == nil && in.Name != "" {
			out = append(out, in)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func saveInstance(dados string, in Instance) error {
	dir := instDir(dados, in.Name)
	if err := os.MkdirAll(filepath.Join(dir, "mods"), 0755); err != nil {
		return err
	}
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "instance.json"), b, 0644)
}

// ---------- itens de busca ----------

type storeItem struct {
	Title string
	Sub   string
	Desc  string
	ID    string
	Src   string // "modrinth" ou "curseforge"
	Kind  int    // 0 = mod, 1 = pacote
}

func shortNum(n int64) string {
	switch {
	case n >= 1000000:
		return fmt.Sprintf("%.1fM", float64(n)/1000000)
	case n >= 1000:
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return strconv.FormatInt(n, 10)
}

func safeJoin(base, rel string) (string, bool) {
	rel = filepath.FromSlash(rel)
	if rel == "" || filepath.IsAbs(rel) || strings.Contains(rel, "..") {
		return "", false
	}
	return filepath.Join(base, rel), true
}

// ---------- Modrinth ----------

func searchModrinth(query string, kind int, game, loader string) ([]storeItem, error) {
	ptype := "mod"
	if kind == 1 {
		ptype = "modpack"
	}
	facets := `[["project_type:` + ptype + `"]`
	if game != "" {
		facets += `,["versions:` + game + `"]`
	}
	if kind == 0 {
		if loader == "quilt" {
			facets += `,["categories:quilt","categories:fabric"]`
		} else {
			facets += `,["categories:fabric"]`
		}
	}
	facets += `]`
	q := neturl.Values{}
	q.Set("query", query)
	q.Set("facets", facets)
	q.Set("limit", "30")
	if query == "" {
		q.Set("index", "downloads")
	}
	b, err := getBytes("https://api.modrinth.com/v2/search?" + q.Encode())
	if err != nil {
		return nil, err
	}
	var m M
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	var out []storeItem
	for _, h := range asL(m["hits"]) {
		d := asM(h)
		out = append(out, storeItem{
			Title: asS(d["title"]),
			Sub:   asS(d["author"]) + "  |  " + shortNum(asN(d["downloads"])) + " baixados",
			Desc:  asS(d["description"]),
			ID:    asS(d["project_id"]),
			Src:   "modrinth",
			Kind:  kind,
		})
	}
	return out, nil
}

func installModrinthMod(it storeItem, in Instance, dados string) error {
	setLoaders(in.Loader)
	modsDir := filepath.Join(instDir(dados, in.Name), "mods")
	os.MkdirAll(modsDir, 0755)
	jobs := collectMods(in.Version, modsDir, []string{it.ID})
	if len(jobs) == 0 {
		return errors.New("nenhum arquivo compativel com " + in.Version + " (" + in.Loader + ")")
	}
	return downloadAll(jobs)
}

func installModrinthPack(it storeItem, dados string) error {
	b, err := getBytes("https://api.modrinth.com/v2/project/" + neturl.PathEscape(it.ID) + "/version")
	if err != nil {
		return err
	}
	var arr []interface{}
	if err := json.Unmarshal(b, &arr); err != nil {
		return err
	}
	var pick M
	for _, a := range arr {
		m := asM(a)
		if pick == nil {
			pick = m
		}
		if asS(m["version_type"]) == "release" {
			pick = m
			break
		}
	}
	if pick == nil {
		return errors.New("o pacote nao tem versoes")
	}
	var f M
	for _, fo := range asL(pick["files"]) {
		fm := asM(fo)
		if f == nil {
			f = fm
		}
		if asB(fm["primary"]) {
			f = fm
		}
	}
	if f == nil {
		return errors.New("o pacote nao tem arquivo")
	}
	tmp := filepath.Join(dados, "tmp", "pack.mrpack")
	fmt.Println("Baixando o pacote...")
	if err := download(Job{URL: asS(f["url"]), Dest: tmp, SHA1: asS(asM(f["hashes"])["sha1"])}); err != nil {
		return err
	}
	defer os.Remove(tmp)
	return installPackZip(tmp, dados, cleanName(it.Title), "")
}

// ---------- CurseForge (precisa de chave de API gratuita) ----------

func cfGet(key, path string) ([]byte, error) {
	b, st, err := doReq("GET", "https://api.curseforge.com/v1"+path, "", nil,
		map[string]string{"x-api-key": key, "Accept": "application/json"}, client)
	if err != nil {
		return nil, err
	}
	if st != 200 {
		return nil, fmt.Errorf("CurseForge respondeu HTTP %d (chave invalida?)", st)
	}
	return b, nil
}

func cfPost(key, path string, payload interface{}) ([]byte, error) {
	body, _ := json.Marshal(payload)
	b, st, err := doReq("POST", "https://api.curseforge.com/v1"+path, "application/json", body,
		map[string]string{"x-api-key": key, "Accept": "application/json"}, client)
	if err != nil {
		return nil, err
	}
	if st != 200 {
		return nil, fmt.Errorf("CurseForge respondeu HTTP %d", st)
	}
	return b, nil
}

func searchCurseForge(key, query string, kind int, game, loader string) ([]storeItem, error) {
	class := "6"
	if kind == 1 {
		class = "4471"
	}
	p := "/mods/search?gameId=432&classId=" + class + "&sortField=2&sortOrder=desc&pageSize=30"
	if query != "" {
		p += "&searchFilter=" + neturl.QueryEscape(query)
	}
	if kind == 0 {
		if game != "" {
			p += "&gameVersion=" + neturl.QueryEscape(game)
		}
		p += "&modLoaderType=4"
	}
	b, err := cfGet(key, p)
	if err != nil {
		return nil, err
	}
	var m M
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	var out []storeItem
	for _, d := range asL(m["data"]) {
		x := asM(d)
		author := ""
		if a := firstM(x["authors"]); a != nil {
			author = asS(a["name"])
		}
		out = append(out, storeItem{
			Title: asS(x["name"]),
			Sub:   author + "  |  " + shortNum(asN(x["downloadCount"])) + " baixados",
			Desc:  asS(x["summary"]),
			ID:    strconv.FormatInt(asN(x["id"]), 10),
			Src:   "curseforge",
			Kind:  kind,
		})
	}
	return out, nil
}

func forgeCDN(fid int64, name string) string {
	return "https://edge.forgecdn.net/files/" + strconv.FormatInt(fid/1000, 10) + "/" + strconv.FormatInt(fid%1000, 10) + "/" + neturl.PathEscape(name)
}

func cfFileJob(f M, dest string) Job {
	fid := asN(f["id"])
	name := filepath.Base(asS(f["fileName"]))
	url := asS(f["downloadUrl"])
	if url == "" {
		url = forgeCDN(fid, name)
	}
	sum := ""
	for _, h := range asL(f["hashes"]) {
		hm := asM(h)
		if asN(hm["algo"]) == 1 {
			sum = asS(hm["value"])
		}
	}
	return Job{URL: url, Dest: dest, SHA1: sum, Size: asN(f["fileLength"])}
}

func installCFMod(key, id string, in Instance, dados string) error {
	modsDir := filepath.Join(instDir(dados, in.Name), "mods")
	os.MkdirAll(modsDir, 0755)
	seen := map[string]bool{}
	var jobs []Job
	var add func(mid string, depth int) bool
	add = func(mid string, depth int) bool {
		if seen[mid] {
			return true
		}
		seen[mid] = true
		b, err := cfGet(key, "/mods/"+mid+"/files?pageSize=10&modLoaderType=4&gameVersion="+neturl.QueryEscape(in.Version))
		if err != nil {
			fmt.Println("  - mod", mid+":", err)
			return false
		}
		var m M
		json.Unmarshal(b, &m)
		var pick M
		for _, d := range asL(m["data"]) {
			x := asM(d)
			if pick == nil {
				pick = x
			}
			if asN(x["releaseType"]) == 1 {
				pick = x
				break
			}
		}
		if pick == nil {
			fmt.Println("  - mod", mid+": sem arquivo para", in.Version)
			return false
		}
		name := filepath.Base(asS(pick["fileName"]))
		jobs = append(jobs, cfFileJob(pick, filepath.Join(modsDir, name)))
		fmt.Println("  + " + name)
		if depth < 2 {
			for _, d := range asL(pick["dependencies"]) {
				dm := asM(d)
				if asN(dm["relationType"]) == 3 {
					add(strconv.FormatInt(asN(dm["modId"]), 10), depth+1)
				}
			}
		}
		return true
	}
	if !add(id, 0) {
		return errors.New("nao achei arquivo compativel com " + in.Version)
	}
	return downloadAll(jobs)
}

func installCFPackByID(key, id, title, dados string) error {
	b, err := cfGet(key, "/mods/"+id+"/files?pageSize=5")
	if err != nil {
		return err
	}
	var m M
	json.Unmarshal(b, &m)
	var pick M
	for _, d := range asL(m["data"]) {
		x := asM(d)
		if pick == nil {
			pick = x
		}
		if asN(x["releaseType"]) == 1 {
			pick = x
			break
		}
	}
	if pick == nil {
		return errors.New("o pacote nao tem arquivos")
	}
	tmp := filepath.Join(dados, "tmp", "pack.zip")
	fmt.Println("Baixando o pacote...")
	if err := download(cfFileJob(pick, tmp)); err != nil {
		return err
	}
	defer os.Remove(tmp)
	return installPackZip(tmp, dados, cleanName(title), key)
}

// ---------- pacotes (.mrpack da Modrinth e .zip do CurseForge) ----------

func readZip(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

func extractOverrides(zr *zip.ReadCloser, prefixes []string, dir string) {
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		for _, pre := range prefixes {
			if !strings.HasPrefix(f.Name, pre) {
				continue
			}
			dest, ok := safeJoin(dir, strings.TrimPrefix(f.Name, pre))
			if !ok {
				break
			}
			os.MkdirAll(filepath.Dir(dest), 0755)
			rc, err := f.Open()
			if err != nil {
				break
			}
			out, err := os.Create(dest)
			if err == nil {
				io.Copy(out, rc)
				out.Close()
			}
			rc.Close()
			break
		}
	}
}

func installPackZip(zp, dados, name, cfKey string) error {
	zr, err := zip.OpenReader(zp)
	if err != nil {
		return err
	}
	defer zr.Close()
	var idx, man *zip.File
	for _, f := range zr.File {
		switch f.Name {
		case "modrinth.index.json":
			idx = f
		case "manifest.json":
			man = f
		}
	}
	if idx != nil {
		return installMrpack(zr, idx, dados, name)
	}
	if man != nil {
		return installCFPack(zr, man, dados, name, cfKey)
	}
	return errors.New("pacote desconhecido (sem modrinth.index.json nem manifest.json)")
}

func installMrpack(zr *zip.ReadCloser, f *zip.File, dados, name string) error {
	b, err := readZip(f)
	if err != nil {
		return err
	}
	var idx M
	if err := json.Unmarshal(b, &idx); err != nil {
		return err
	}
	deps := asM(idx["dependencies"])
	mc := asS(deps["minecraft"])
	loader := ""
	switch {
	case deps["fabric-loader"] != nil:
		loader = "fabric"
	case deps["quilt-loader"] != nil:
		loader = "quilt"
	case deps["forge"] != nil || deps["neoforge"] != nil:
		return errors.New("este pacote usa Forge/NeoForge, que o launcher ainda nao suporta (use pacotes Fabric ou Quilt)")
	}
	if mc == "" {
		return errors.New("o pacote nao informa a versao do Minecraft")
	}
	if name == "" {
		name = cleanName(asS(idx["name"]))
	}
	if name == "" {
		name = "pacote"
	}
	dir := instDir(dados, name)
	var jobs []Job
	for _, fo := range asL(idx["files"]) {
		fm := asM(fo)
		if asS(asM(fm["env"])["client"]) == "unsupported" {
			continue
		}
		dest, ok := safeJoin(dir, asS(fm["path"]))
		urls := asL(fm["downloads"])
		if !ok || len(urls) == 0 {
			continue
		}
		jobs = append(jobs, Job{URL: asS(urls[0]), Dest: dest, SHA1: asS(asM(fm["hashes"])["sha1"]), Size: asN(fm["fileSize"])})
	}
	fmt.Printf("Baixando %d arquivos do pacote...\n", len(jobs))
	if err := downloadAll(jobs); err != nil {
		return err
	}
	extractOverrides(zr, []string{"overrides/", "client-overrides/"}, dir)
	fmt.Println("Pacote instalado na instancia", name)
	return saveInstance(dados, Instance{Name: name, Version: mc, Loader: loader, Pack: asS(idx["name"])})
}

func installCFPack(zr *zip.ReadCloser, f *zip.File, dados, name, key string) error {
	if key == "" {
		return errors.New("pacotes do CurseForge precisam da chave de API (aba Conta)")
	}
	b, err := readZip(f)
	if err != nil {
		return err
	}
	var man M
	if err := json.Unmarshal(b, &man); err != nil {
		return err
	}
	mcm := asM(man["minecraft"])
	mc := asS(mcm["version"])
	loader := ""
	for _, ml := range asL(mcm["modLoaders"]) {
		id := asS(asM(ml)["id"])
		switch {
		case strings.HasPrefix(id, "fabric-"):
			loader = "fabric"
		case strings.HasPrefix(id, "quilt-"):
			loader = "quilt"
		case strings.HasPrefix(id, "forge-"), strings.HasPrefix(id, "neoforge-"):
			return errors.New("este pacote usa Forge/NeoForge, que o launcher ainda nao suporta (use pacotes Fabric ou Quilt)")
		}
	}
	if mc == "" {
		return errors.New("o pacote nao informa a versao do Minecraft")
	}
	if name == "" {
		name = cleanName(asS(man["name"]))
	}
	if name == "" {
		name = "pacote"
	}
	dir := instDir(dados, name)
	var ids []int64
	for _, fo := range asL(man["files"]) {
		ids = append(ids, asN(asM(fo)["fileID"]))
	}
	var jobs []Job
	for i := 0; i < len(ids); i += 50 {
		end := i + 50
		if end > len(ids) {
			end = len(ids)
		}
		rb, err := cfPost(key, "/mods/files", M{"fileIds": ids[i:end]})
		if err != nil {
			return err
		}
		var rm M
		json.Unmarshal(rb, &rm)
		for _, d := range asL(rm["data"]) {
			x := asM(d)
			fname := filepath.Base(asS(x["fileName"]))
			sub := "mods"
			if strings.HasSuffix(strings.ToLower(fname), ".zip") {
				sub = "resourcepacks"
			}
			jobs = append(jobs, cfFileJob(x, filepath.Join(dir, sub, fname)))
		}
	}
	fmt.Printf("Baixando %d arquivos do pacote...\n", len(jobs))
	if err := downloadAll(jobs); err != nil {
		return err
	}
	ov := asS(man["overrides"])
	if ov == "" {
		ov = "overrides"
	}
	extractOverrides(zr, []string{ov + "/"}, dir)
	fmt.Println("Pacote instalado na instancia", name)
	return saveInstance(dados, Instance{Name: name, Version: mc, Loader: loader, Pack: asS(man["name"])})
}

// ---------- link direto, mods instalados ----------

func installURL(dados, raw string, in *Instance, cfKey string) error {
	u, err := neturl.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("link invalido")
	}
	name := pathpkg.Base(u.Path)
	low := strings.ToLower(name)
	switch {
	case strings.HasSuffix(low, ".mrpack"), strings.HasSuffix(low, ".zip"):
		tmp := filepath.Join(dados, "tmp", "link.pack")
		fmt.Println("Baixando o pacote...")
		if err := download(Job{URL: raw, Dest: tmp}); err != nil {
			return err
		}
		defer os.Remove(tmp)
		return installPackZip(tmp, dados, cleanName(strings.TrimSuffix(name, pathpkg.Ext(name))), cfKey)
	case strings.HasSuffix(low, ".jar"):
		if in == nil {
			return errors.New("crie ou escolha uma instancia antes de instalar mods")
		}
		dest := filepath.Join(instDir(dados, in.Name), "mods", filepath.Base(name))
		fmt.Println("Baixando", name)
		return downloadAll([]Job{{URL: raw, Dest: dest}})
	}
	return errors.New("link nao reconhecido (use um arquivo .jar, .mrpack ou .zip)")
}

func listInstalled(dados string, in Instance) []storeItem {
	var out []storeItem
	ents, err := os.ReadDir(filepath.Join(instDir(dados, in.Name), "mods"))
	if err != nil {
		return out
	}
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(n), ".jar") {
			continue
		}
		out = append(out, storeItem{Title: n, Sub: "instalado", ID: n, Src: "local"})
	}
	return out
}

func doInstall(dados string, it storeItem, in *Instance, cfKey string) error {
	switch {
	case it.Src == "modrinth" && it.Kind == 0:
		return installModrinthMod(it, *in, dados)
	case it.Src == "modrinth":
		return installModrinthPack(it, dados)
	case it.Src == "curseforge" && it.Kind == 0:
		return installCFMod(cfKey, it.ID, *in, dados)
	case it.Src == "curseforge":
		return installCFPackByID(cfKey, it.ID, it.Title, dados)
	}
	return errors.New("origem desconhecida")
}
