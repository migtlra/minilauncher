// Interface grafica do MiniLauncher: janela escura, limpa, desenhada direto com a API do Windows (GDI).
// Nao usa nenhuma biblioteca externa nem arquivo de recursos.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

func init() {
	runtime.LockOSThread() // a fila de mensagens do Windows e por thread
}

const (
	winW = 780
	winH = 580

	wmDestroy   = 0x0002
	wmPaint     = 0x000F
	wmErase     = 0x0014
	wmKeyDown   = 0x0100
	wmChar      = 0x0102
	wmTimer     = 0x0113
	wmMouseMove = 0x0200
	wmLDown     = 0x0201
	wmLUp       = 0x0202
	wmWheel     = 0x020A
	wmRefresh   = 0x0401

	dtLeft    = 0x0000
	dtCenter  = 0x0001
	dtRight   = 0x0002
	dtVCenter = 0x0004
	dtWord    = 0x0010
	dtSingle  = 0x0020
	dtNoPfx   = 0x0800
	dtEllips  = 0x8000

	rowH  = 30
	listX = 36
	listY = 228
	listW = 352
	listH = 204

	slX = 428
	slY = 300
	slW = 206
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	pRegisterClassEx  = user32.NewProc("RegisterClassExW")
	pCreateWindowEx   = user32.NewProc("CreateWindowExW")
	pDefWindowProc    = user32.NewProc("DefWindowProcW")
	pGetMessage       = user32.NewProc("GetMessageW")
	pTranslateMessage = user32.NewProc("TranslateMessage")
	pDispatchMessage  = user32.NewProc("DispatchMessageW")
	pPostQuitMessage  = user32.NewProc("PostQuitMessage")
	pShowWindow       = user32.NewProc("ShowWindow")
	pUpdateWindow     = user32.NewProc("UpdateWindow")
	pLoadCursor       = user32.NewProc("LoadCursorW")
	pBeginPaint       = user32.NewProc("BeginPaint")
	pEndPaint         = user32.NewProc("EndPaint")
	pInvalidateRect   = user32.NewProc("InvalidateRect")
	pPostMessage      = user32.NewProc("PostMessageW")
	pSetTimer         = user32.NewProc("SetTimer")
	pSetCapture       = user32.NewProc("SetCapture")
	pReleaseCapture   = user32.NewProc("ReleaseCapture")
	pGetSystemMetrics = user32.NewProc("GetSystemMetrics")
	pAdjustWindowRect = user32.NewProc("AdjustWindowRect")
	pFillRect         = user32.NewProc("FillRect")
	pDrawText         = user32.NewProc("DrawTextW")
	pMessageBox       = user32.NewProc("MessageBoxW")

	pCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	pCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	pSelectObject           = gdi32.NewProc("SelectObject")
	pDeleteObject           = gdi32.NewProc("DeleteObject")
	pDeleteDC               = gdi32.NewProc("DeleteDC")
	pBitBlt                 = gdi32.NewProc("BitBlt")
	pCreateSolidBrush       = gdi32.NewProc("CreateSolidBrush")
	pCreatePen              = gdi32.NewProc("CreatePen")
	pGetStockObject         = gdi32.NewProc("GetStockObject")
	pRoundRect              = gdi32.NewProc("RoundRect")
	pSetTextColor           = gdi32.NewProc("SetTextColor")
	pSetBkMode              = gdi32.NewProc("SetBkMode")
	pCreateFont             = gdi32.NewProc("CreateFontW")
	pGetTextExtent          = gdi32.NewProc("GetTextExtentPoint32W")
	pIntersectClipRect      = gdi32.NewProc("IntersectClipRect")
	pSelectClipRgn          = gdi32.NewProc("SelectClipRgn")

	pGetModuleHandle = kernel32.NewProc("GetModuleHandleW")
)

type winRect struct{ L, T, R, B int32 }
type winPoint struct{ X, Y int32 }

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type paintStruct struct {
	Hdc         uintptr
	Erase       int32
	Paint       winRect
	Restore     int32
	IncUpdate   int32
	RgbReserved [32]byte
}

type hit struct {
	r  winRect
	id string
	n  int
}

type guiState struct {
	mu    sync.Mutex
	hwnd  uintptr
	base  string
	dados string

	vers   []Ver
	filter string
	search string
	sel    string
	scroll int

	nick      string
	nivel     int
	ram       int
	ramMin    int
	ramMax    int
	skipSound bool
	tex       bool

	focus string
	caret bool

	running bool
	prog    int
	progMax int
	status  string
	logs    []string

	hits     []hit
	down     bool
	mode     string
	startY   int
	startScr int
	moved    bool
	pressIdx int

	fTitle, fH, fN, fS uintptr
}

var g guiState

// ---------- cores ----------

func rgb(r, gg, b int) uintptr { return uintptr(r | gg<<8 | b<<16) }

var (
	cBg     = rgb(15, 18, 25)
	cPanel  = rgb(25, 30, 40)
	cPanel2 = rgb(35, 41, 54)
	cLine   = rgb(52, 60, 77)
	cText   = rgb(233, 237, 245)
	cMuted  = rgb(139, 150, 171)
	cAccent = rgb(76, 139, 245)
	cGreen  = rgb(44, 190, 116)
	cGreenD = rgb(30, 130, 80)
	cRed    = rgb(235, 94, 94)
	cWarn   = rgb(240, 182, 64)
	cWhite  = rgb(255, 255, 255)
)

// ---------- primitivas de desenho ----------

func u(v int) uintptr { return uintptr(int32(v)) }

func R(l, t, w, h int) winRect {
	return winRect{int32(l), int32(t), int32(l + w), int32(t + h)}
}

var brushes = map[uintptr]uintptr{}
var pens = map[uintptr]uintptr{}

func brush(c uintptr) uintptr {
	if b, ok := brushes[c]; ok {
		return b
	}
	b, _, _ := pCreateSolidBrush.Call(c)
	brushes[c] = b
	return b
}

func pen(c uintptr) uintptr {
	if p, ok := pens[c]; ok {
		return p
	}
	p, _, _ := pCreatePen.Call(0, 1, c)
	pens[c] = p
	return p
}

func fill(dc uintptr, r winRect, c uintptr) {
	pFillRect.Call(dc, uintptr(unsafe.Pointer(&r)), brush(c))
}

func rrect(dc uintptr, r winRect, rad int, fillc uintptr, border uintptr, hasBorder bool) {
	var pn uintptr
	if hasBorder {
		pn = pen(border)
	} else {
		pn, _, _ = pGetStockObject.Call(8) // NULL_PEN
	}
	pSelectObject.Call(dc, pn)
	pSelectObject.Call(dc, brush(fillc))
	pRoundRect.Call(dc, u(int(r.L)), u(int(r.T)), u(int(r.R)), u(int(r.B)), u(rad*2), u(rad*2))
}

func drawText(dc uintptr, s string, r winRect, col, font, flags uintptr) {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return
	}
	pSelectObject.Call(dc, font)
	pSetTextColor.Call(dc, col)
	pSetBkMode.Call(dc, 1)
	pDrawText.Call(dc, uintptr(unsafe.Pointer(p)), ^uintptr(0), uintptr(unsafe.Pointer(&r)), flags)
}

func textW(dc, font uintptr, s string) int {
	u16 := syscall.StringToUTF16(s)
	var sz struct{ cx, cy int32 }
	pSelectObject.Call(dc, font)
	pGetTextExtent.Call(dc, uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1), uintptr(unsafe.Pointer(&sz)))
	return int(sz.cx)
}

func mkFont(h int, bold bool) uintptr {
	w := 400
	if bold {
		w = 700
	}
	face, _ := syscall.UTF16PtrFromString("Segoe UI")
	f, _, _ := pCreateFont.Call(u(-h), 0, 0, 0, uintptr(w), 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(face)))
	return f
}

func addHit(r winRect, id string, n int) {
	g.hits = append(g.hits, hit{r, id, n})
}

func hitAt(x, y int) *hit {
	for i := len(g.hits) - 1; i >= 0; i-- {
		h := &g.hits[i]
		if x >= int(h.r.L) && x < int(h.r.R) && y >= int(h.r.T) && y < int(h.r.B) {
			return h
		}
	}
	return nil
}

// ---------- componentes ----------

func chip(dc uintptr, r winRect, label string, on bool, id string, n int) {
	bg, fg := cPanel2, cMuted
	if on {
		bg, fg = cAccent, cWhite
	}
	rrect(dc, r, 8, bg, 0, false)
	drawText(dc, label, r, fg, g.fS, dtCenter|dtVCenter|dtSingle)
	addHit(r, id, n)
}

func ghostButton(dc uintptr, r winRect, label, id string) {
	rrect(dc, r, 8, cPanel2, cLine, true)
	drawText(dc, label, r, cText, g.fS, dtCenter|dtVCenter|dtSingle)
	addHit(r, id, 0)
}

func checkbox(dc uintptr, x, y int, label string, on bool, id string) {
	box := R(x, y, 20, 20)
	if on {
		rrect(dc, box, 5, cAccent, 0, false)
		drawText(dc, "x", box, cWhite, g.fH, dtCenter|dtVCenter|dtSingle)
	} else {
		rrect(dc, box, 5, cPanel2, cLine, true)
	}
	drawText(dc, label, R(x+30, y-2, 280, 24), cText, g.fN, dtLeft|dtVCenter|dtSingle)
	addHit(R(x, y-2, 300, 24), id, 0)
}

func inputBox(dc uintptr, r winRect, val, placeholder, id string) {
	focus := g.focus == id
	border := cLine
	if focus {
		border = cAccent
	}
	rrect(dc, r, 8, cPanel2, border, true)
	tr := winRect{r.L + 12, r.T, r.R - 12, r.B}
	if val == "" && !focus {
		drawText(dc, placeholder, tr, cMuted, g.fN, dtLeft|dtVCenter|dtSingle)
	} else {
		tw := textW(dc, g.fN, val)
		flags := uintptr(dtLeft | dtVCenter | dtSingle | dtNoPfx)
		if tw > int(tr.R-tr.L)-4 {
			flags = dtRight | dtVCenter | dtSingle | dtNoPfx
		}
		drawText(dc, val, tr, cText, g.fN, flags)
		if focus && g.caret {
			x := int(tr.L) + tw + 1
			if x > int(tr.R) {
				x = int(tr.R)
			}
			fill(dc, R(x, int(r.T)+8, 2, int(r.B-r.T)-16), cText)
		}
	}
	addHit(r, id, 0)
}

// ---------- dados da interface ----------

var levelNames = []string{"0", "1", "2", "3", "4"}
var levelDesc = []string{
	"Nenhuma: versao original do jogo, so com ajustes leves de Java.",
	"Segura: Fabric + 7 mods essenciais (Sodium, Lithium, FerriteCore...).",
	"Forte: Segura + cerca de 14 mods de renderizacao, memoria e rede.",
	"Maxima: Forte + geracao de mundo, threads e redstone mais rapidos.",
	"EXTREMA: tudo + abertura rapida, sem sons e opcoes no minimo.",
}

func filteredIdx() []int {
	var out []int
	q := strings.ToLower(g.search)
	for i, v := range g.vers {
		if g.filter != "" && v.Type != g.filter {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(v.ID), q) {
			continue
		}
		out = append(out, i)
	}
	return out
}

func maxScroll() int {
	m := len(filteredIdx())*rowH - (listH - 8)
	if m < 0 {
		m = 0
	}
	return m
}

func clampScroll() {
	if g.scroll > maxScroll() {
		g.scroll = maxScroll()
	}
	if g.scroll < 0 {
		g.scroll = 0
	}
}

func selectVersion(id string) {
	if id == "" {
		return
	}
	g.sel = id
	find := func() int {
		for i, ix := range filteredIdx() {
			if g.vers[ix].ID == id {
				return i
			}
		}
		return -1
	}
	pos := find()
	if pos < 0 {
		g.filter, g.search = "", ""
		pos = find()
	}
	if pos >= 0 {
		g.scroll = pos*rowH - (listH-8)/2 + rowH/2
		clampScroll()
	}
}

func typeTag(t string) (string, uintptr) {
	switch t {
	case "release":
		return "release", cGreen
	case "snapshot":
		return "snapshot", cWarn
	case "old_beta":
		return "beta", cAccent
	case "old_alpha":
		return "alpha", cMuted
	}
	return t, cMuted
}

// ---------- pintura ----------

func paintAll(dc uintptr) {
	g.hits = g.hits[:0]
	fill(dc, R(0, 0, winW, winH), cBg)

	// cabecalho
	drawText(dc, "MiniLauncher", R(28, 12, 400, 36), cText, g.fTitle, dtLeft|dtVCenter|dtSingle)
	drawText(dc, "Minecraft Java  |  todas as versoes  |  ultra otimizado", R(30, 48, 560, 20), cMuted, g.fS, dtLeft|dtVCenter|dtSingle)
	rrect(dc, R(598, 22, 158, 30), 15, cPanel, cLine, true)
	drawText(dc, fmt.Sprintf("RAM do PC: %d MB", totalRAMMB()), R(598, 22, 158, 30), cMuted, g.fS, dtCenter|dtVCenter|dtSingle)

	for i, t := range []string{"Jogar", "Loja", "Conta"} {
		chip(dc, R(250+i*92, 14, 86, 28), t, s2.tab == i, "tab", i)
	}
	switch s2.tab {
	case 1:
		paintStore(dc)
	case 2:
		paintAccount(dc)
	default:
		paintPlay(dc)
	}
	paintLog(dc)
}

func paintPlay(dc uintptr) {
	// ===== painel esquerdo: versoes =====
	rrect(dc, R(24, 84, 376, 400), 14, cPanel, 0, false)
	drawText(dc, "VERSAO", R(36, 94, 80, 20), cMuted, g.fH, dtLeft|dtVCenter|dtSingle)
	instChooser(dc, R(110, 90, 278, 26))
	chips := []struct{ label, t string }{{"Todas", ""}, {"Release", "release"}, {"Snapshot", "snapshot"}, {"Beta", "old_beta"}, {"Alpha", "old_alpha"}}
	widths := []int{54, 66, 80, 50, 54}
	cx := 36
	for i, c := range chips {
		chip(dc, R(cx, 120, widths[i], 28), c.label, g.filter == c.t, "chip", i)
		cx += widths[i] + 8
	}
	inputBox(dc, R(36, 156, 352, 32), g.search, "Buscar versao (ex: 1.21, 26, w)", "search")
	ghostButton(dc, R(36, 194, 170, 26), "Ultima release", "latrel")
	ghostButton(dc, R(218, 194, 170, 26), "Ultimo snapshot", "latsnap")

	// lista
	listR := R(listX, listY, listW, listH)
	rrect(dc, listR, 10, cPanel2, 0, false)
	addHit(listR, "listbg", 0)
	fl := filteredIdx()
	content := len(fl) * rowH
	viewTop := listY + 4
	viewH := listH - 8
	clampScroll()
	cl, cw := listX+4, listW-8-16
	pIntersectClipRect.Call(dc, u(cl), u(viewTop), u(cl+cw), u(viewTop+viewH))
	if len(fl) == 0 {
		drawText(dc, "Nenhuma versao encontrada.", R(cl, viewTop, cw, viewH), cMuted, g.fN, dtCenter|dtVCenter|dtSingle)
	}
	for i := g.scroll / rowH; i < len(fl); i++ {
		y := viewTop + i*rowH - g.scroll
		if y >= viewTop+viewH {
			break
		}
		v := g.vers[fl[i]]
		row := R(cl, y, cw, rowH-2)
		if v.ID == g.sel {
			rrect(dc, row, 7, cAccent, 0, false)
		}
		drawText(dc, v.ID, R(cl+10, y, cw-90, rowH-2), cText, g.fN, dtLeft|dtVCenter|dtSingle|dtEllips|dtNoPfx)
		tag, col := typeTag(v.Type)
		if v.ID == g.sel {
			col = cWhite
		}
		drawText(dc, tag, R(cl+cw-86, y, 76, rowH-2), col, g.fS, dtRight|dtVCenter|dtSingle)
		top, bot := y, y+rowH-2
		if top < viewTop {
			top = viewTop
		}
		if bot > viewTop+viewH {
			bot = viewTop + viewH
		}
		if bot > top {
			addHit(winRect{int32(cl), int32(top), int32(cl + cw), int32(bot)}, "row", fl[i])
		}
	}
	pSelectClipRgn.Call(dc, 0)
	if content > viewH {
		trackX := listX + listW - 12
		rrect(dc, R(trackX, viewTop, 6, viewH), 3, cPanel, 0, false)
		th := viewH * viewH / content
		if th < 28 {
			th = 28
		}
		ty := viewTop
		if ms := maxScroll(); ms > 0 {
			ty = viewTop + g.scroll*(viewH-th)/ms
		}
		rrect(dc, R(trackX, ty, 6, th), 3, cMuted, 0, false)
		addHit(R(trackX-8, viewTop, 22, viewH), "sbar", 0)
	}
	drawText(dc, selectedLine(), R(36, 440, 352, 30), cText, g.fH, dtLeft|dtVCenter|dtSingle|dtEllips|dtNoPfx)

	// ===== painel direito: opcoes =====
	rrect(dc, R(416, 84, 340, 400), 14, cPanel, 0, false)
	nickArea(dc)

	drawText(dc, "OTIMIZACAO", R(428, 160, 200, 20), cMuted, g.fH, dtLeft|dtVCenter|dtSingle)
	for i, name := range levelNames {
		bx := 428 + i*64
		r := R(bx, 182, 58, 34)
		bg, fg := cPanel2, cText
		if g.nivel == i {
			bg, fg = cAccent, cWhite
			if i == 4 {
				bg = cRed
			}
		}
		rrect(dc, r, 8, bg, 0, false)
		drawText(dc, name, r, fg, g.fH, dtCenter|dtVCenter|dtSingle)
		addHit(r, "lvl", i)
	}
	drawText(dc, levelDesc[g.nivel], R(428, 222, 316, 40), cMuted, g.fS, dtLeft|dtWord)

	drawText(dc, "MEMORIA", R(428, 268, 100, 20), cMuted, g.fH, dtLeft|dtVCenter|dtSingle)
	drawText(dc, fmt.Sprintf("%d MB", g.ram), R(540, 268, 204, 20), cText, g.fH, dtRight|dtVCenter|dtSingle)
	rrect(dc, R(slX, slY, slW, 6), 3, cPanel2, 0, false)
	frac := 0
	if g.ramMax > g.ramMin {
		frac = (g.ram - g.ramMin) * slW / (g.ramMax - g.ramMin)
	}
	rrect(dc, R(slX, slY, frac, 6), 3, cAccent, 0, false)
	rrect(dc, R(slX+frac-9, slY-6, 18, 18), 9, cWhite, 0, false)
	addHit(R(slX-10, slY-14, slW+20, 34), "slider", 0)
	ghostButton(dc, R(662, 289, 82, 28), "Auto", "auto")

	checkbox(dc, 428, 332, "Pular download de sons", g.skipSound, "snd")
	checkbox(dc, 428, 360, "Texturas minimas (so nivel 4)", g.tex, "tex")

	// botao jogar
	pr := R(428, 392, 316, 48)
	if g.running {
		rrect(dc, pr, 12, cPanel2, 0, false)
		drawText(dc, "EM EXECUCAO...", pr, cMuted, g.fH, dtCenter|dtVCenter|dtSingle)
	} else {
		rrect(dc, pr, 12, cGreen, 0, false)
		drawText(dc, "JOGAR", pr, cWhite, g.fTitle, dtCenter|dtVCenter|dtSingle)
		addHit(pr, "play", 0)
	}

	// progresso e status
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

func paintLog(dc uintptr) {
	// ===== painel de log =====
	rrect(dc, R(24, 496, 732, 76), 14, cPanel, 0, false)
	start := len(g.logs) - 4
	if start < 0 {
		start = 0
	}
	ly := 502
	for _, line := range g.logs[start:] {
		col := cMuted
		if strings.HasPrefix(line, "ERRO") || strings.Contains(line, "falhou") {
			col = cRed
		}
		drawText(dc, line, R(38, ly, 704, 16), col, g.fS, dtLeft|dtVCenter|dtSingle|dtEllips|dtNoPfx)
		ly += 17
	}
}

func onPaint(hwnd uintptr) {
	var ps paintStruct
	hdc, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	mem, _, _ := pCreateCompatibleDC.Call(hdc)
	bmp, _, _ := pCreateCompatibleBitmap.Call(hdc, winW, winH)
	old, _, _ := pSelectObject.Call(mem, bmp)
	g.mu.Lock()
	paintAll(mem)
	g.mu.Unlock()
	pBitBlt.Call(hdc, 0, 0, winW, winH, mem, 0, 0, 0x00CC0020)
	pSelectObject.Call(mem, old)
	pDeleteObject.Call(bmp)
	pDeleteDC.Call(mem)
	pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
}

func refresh() {
	pPostMessage.Call(g.hwnd, wmRefresh, 0, 0)
}

func invalidate(hwnd uintptr) {
	pInvalidateRect.Call(hwnd, 0, 0)
}

// ---------- entrada do usuario ----------

func setRamFromX(x int) {
	f := x - slX
	if f < 0 {
		f = 0
	}
	if f > slW {
		f = slW
	}
	v := g.ramMin + f*(g.ramMax-g.ramMin)/slW
	v = (v / 64) * 64
	if v < g.ramMin {
		v = g.ramMin
	}
	if v > g.ramMax {
		v = g.ramMax
	}
	g.ram = v
}

func setScrollFromY(y int) {
	f := y - (listY + 4)
	vh := listH - 8
	if f < 0 {
		f = 0
	}
	if f > vh {
		f = vh
	}
	g.scroll = f * maxScroll() / vh
	clampScroll()
}

func onDown(hwnd uintptr, x, y int) {
	g.down, g.moved, g.mode, g.pressIdx = true, false, "", -1
	pSetCapture.Call(hwnd)
	h := hitAt(x, y)
	if h == nil {
		g.focus = ""
		return
	}
	if fieldPtr(h.id) == nil {
		g.focus = ""
	}
	if onDown2(hwnd, h, x, y) {
		return
	}
	switch h.id {
	case "row":
		g.mode, g.pressIdx, g.startY, g.startScr = "list", h.n, y, g.scroll
	case "listbg":
		g.mode, g.startY, g.startScr = "list", y, g.scroll
	case "sbar":
		g.mode = "sbar"
		setScrollFromY(y)
	case "slider":
		g.mode = "slider"
		setRamFromX(x)
	case "chip":
		g.filter = []string{"", "release", "snapshot", "old_beta", "old_alpha"}[h.n]
		g.scroll = 0
	case "lvl":
		g.nivel = h.n
		if h.n >= 4 {
			g.skipSound = true
		}
	case "auto":
		g.ram = recommendedRAM()
		if g.ram > g.ramMax {
			g.ram = g.ramMax
		}
		if g.ram < g.ramMin {
			g.ram = g.ramMin
		}
	case "snd":
		g.skipSound = !g.skipSound
	case "tex":
		g.tex = !g.tex
	case "nick", "search":
		g.focus = h.id
		g.caret = true
	case "latrel":
		selectVersion(latestRelease)
	case "latsnap":
		selectVersion(latestSnapshot)
	case "play":
		startGame()
	}
}

func onMove(x, y int) {
	if !g.down {
		return
	}
	if onMove2(x, y) {
		return
	}
	switch g.mode {
	case "list":
		dy := y - g.startY
		if dy > 6 || dy < -6 {
			g.moved = true
		}
		if g.moved {
			g.scroll = g.startScr - dy
			clampScroll()
		}
	case "slider":
		setRamFromX(x)
	case "sbar":
		setScrollFromY(y)
	}
}

func onUp() {
	onUp2()
	if g.mode == "list" && !g.moved && g.pressIdx >= 0 && g.pressIdx < len(g.vers) {
		g.sel = g.vers[g.pressIdx].ID
	}
	g.down, g.mode = false, ""
	pReleaseCapture.Call()
}

func onChar(ch rune) {
	if onChar2(ch) {
		return
	}
	if g.focus == "" {
		return
	}
	switch {
	case ch == 8: // backspace
		var s *string
		if g.focus == "nick" {
			s = &g.nick
		} else {
			s = &g.search
		}
		r := []rune(*s)
		if len(r) > 0 {
			*s = string(r[:len(r)-1])
		}
		g.scroll = 0
	case ch == 13 || ch == 27:
		g.focus = ""
	case ch >= 32 && ch != 127:
		if g.focus == "nick" {
			ok := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_'
			if ok && len([]rune(g.nick)) < 16 {
				g.nick += string(ch)
			}
		} else if len([]rune(g.search)) < 24 {
			g.search += string(ch)
			g.scroll = 0
		}
	}
}

func wndProc(hwnd, m, wp, lp uintptr) uintptr {
	switch m {
	case wmPaint:
		onPaint(hwnd)
		return 0
	case wmErase:
		return 1
	case wmDestroy:
		pPostQuitMessage.Call(0)
		return 0
	case wmRefresh:
		invalidate(hwnd)
		return 0
	case wmTimer:
		g.mu.Lock()
		if g.focus != "" {
			g.caret = !g.caret
			invalidate(hwnd)
		}
		g.mu.Unlock()
		return 0
	case wmLDown, wmLUp, wmMouseMove:
		x := int(int16(lp & 0xFFFF))
		y := int(int16((lp >> 16) & 0xFFFF))
		g.mu.Lock()
		switch m {
		case wmLDown:
			onDown(hwnd, x, y)
		case wmMouseMove:
			onMove(x, y)
		case wmLUp:
			onUp()
		}
		g.mu.Unlock()
		invalidate(hwnd)
		return 0
	case wmWheel:
		delta := int(int16((wp >> 16) & 0xFFFF))
		g.mu.Lock()
		if s2.tab == 1 {
			s2.scroll -= delta / 120 * rh2 * 3
			clampScroll2()
		} else {
			g.scroll -= delta / 120 * rowH * 3
			clampScroll()
		}
		g.mu.Unlock()
		invalidate(hwnd)
		return 0
	case wmChar:
		g.mu.Lock()
		onChar(rune(wp))
		g.mu.Unlock()
		invalidate(hwnd)
		return 0
	case wmKeyDown:
		if wp == 27 {
			g.mu.Lock()
			g.focus = ""
			g.mu.Unlock()
			invalidate(hwnd)
		}
		return 0
	}
	r, _, _ := pDefWindowProc.Call(hwnd, m, wp, lp)
	return r
}

// ---------- jogo ----------

func playLoop(base, dados string, v *Ver, nome string, ram int, semSom bool, nivel int) error {
	for {
		err := launch(base, dados, v, nome, ram, semSom, nivel)
		if err == nil {
			return nil
		}
		if errors.Is(err, errCrash) && nivel > 1 {
			nivel--
			fmt.Printf("\nO jogo fechou com erro. Tentando de novo com menos mods (nivel %d)...\n\n", nivel)
			continue
		}
		return err
	}
}

// startGame e chamada com g.mu travado.
func startGame() {
	if g.running {
		return
	}
	v := findVer(g.vers, g.sel)
	inst := curInstance()
	if inst != nil {
		v = findVer(g.vers, inst.Version)
	}
	if v == nil {
		g.status = "Erro: escolha uma versao na lista (ou a versao da instancia nao existe)."
		return
	}
	curInst = inst
	accountOffline = s2.offline
	g.running = true
	g.prog, g.progMax = 0, 0
	g.status = "Preparando..."
	nick, ram, nivel, snd := g.nick, g.ram, g.nivel, g.skipSound
	lowTex = g.tex && nivel >= 4
	saveGUICfg()
	go func() {
		err := playLoop(g.base, g.dados, v, nick, ram, snd, nivel)
		g.mu.Lock()
		g.running = false
		g.prog, g.progMax = 0, 0
		if err != nil {
			msg := err.Error()
			g.logs = append(g.logs, "ERRO: "+msg)
			if len(msg) > 70 {
				msg = msg[:70] + "..."
			}
			g.status = "Erro: " + msg
		} else {
			g.status = "Jogo encerrado."
		}
		g.mu.Unlock()
		refresh()
	}()
}

// ---------- log (captura o que o launcher imprime) ----------

var progRe = regexp.MustCompile(`^(\d+)/(\d+) arquivos`)

func splitCRLF(data []byte, atEOF bool) (int, []byte, error) {
	for i, b := range data {
		if b == '\n' || b == '\r' {
			return i + 1, data[:i], nil
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func onLogLine(s string) {
	if s == "" {
		return
	}
	g.mu.Lock()
	if m := progRe.FindStringSubmatch(s); m != nil {
		g.prog, _ = strconv.Atoi(m[1])
		g.progMax, _ = strconv.Atoi(m[2])
		g.status = "Baixando " + m[1] + "/" + m[2] + " arquivos..."
	} else {
		g.logs = append(g.logs, s)
		if len(g.logs) > 300 {
			g.logs = g.logs[len(g.logs)-300:]
		}
		if !strings.HasPrefix(s, "---") {
			g.status = s
			g.prog, g.progMax = 0, 0
		}
	}
	g.mu.Unlock()
	refresh()
}

func captureStdout() {
	r, w, err := os.Pipe()
	if err != nil {
		return
	}
	os.Stdout = w
	go func() {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		sc.Split(splitCRLF)
		for sc.Scan() {
			onLogLine(strings.TrimSpace(sc.Text()))
		}
	}()
}

// ---------- configuracao salva ----------

func guiCfgPath() string { return filepath.Join(g.dados, "gui.ini") }

func loadGUICfg() {
	b, err := os.ReadFile(guiCfgPath())
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		i := strings.Index(line, "=")
		if i < 1 {
			continue
		}
		k, v := line[:i], line[i+1:]
		switch k {
		case "nick":
			g.nick = v
		case "versao":
			g.sel = v
		case "nivel":
			if n, e := strconv.Atoi(v); e == nil && n >= 0 && n <= 4 {
				g.nivel = n
			}
		case "ram":
			if n, e := strconv.Atoi(v); e == nil && n >= g.ramMin && n <= g.ramMax {
				g.ram = n
			}
		case "som":
			g.skipSound = v == "1"
		case "tex":
			g.tex = v == "1"
		}
	}
}

func saveGUICfg() {
	b2s := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}
	txt := "nick=" + g.nick + "\nversao=" + g.sel + "\nnivel=" + strconv.Itoa(g.nivel) +
		"\nram=" + strconv.Itoa(g.ram) + "\nsom=" + b2s(g.skipSound) + "\ntex=" + b2s(g.tex) + "\n"
	os.WriteFile(guiCfgPath(), []byte(txt), 0644)
}

// ---------- inicio ----------

func initState() {
	g.nick = "Jogador"
	g.nivel = 3
	g.tex = true
	g.ramMin = 128
	g.ramMax = 4096
	if t := totalRAMMB(); t > 0 {
		g.ramMax = t * 3 / 4
	}
	if g.ramMax < 1024 {
		g.ramMax = 1024
	}
	if g.ramMax > 8192 {
		g.ramMax = 8192
	}
	if !is64() && g.ramMax > 1400 {
		g.ramMax = 1400
	}
	g.ram = recommendedRAM()
	if g.ram > g.ramMax {
		g.ram = g.ramMax
	}
	g.status = "Carregando versoes..."
	g.sel = "1.8.9"
	loadGUICfg()
	initState2()
}

func startLoading() {
	go func() {
		vers, err := loadVersions(g.dados)
		g.mu.Lock()
		if err != nil {
			g.status = "Erro: sem internet e sem lista de versoes salva."
		} else {
			g.vers = vers
			g.status = fmt.Sprintf("%d versoes disponiveis.", len(vers))
			if findVer(vers, g.sel) == nil && len(vers) > 0 {
				g.sel = vers[0].ID
			}
			selectVersion(g.sel)
		}
		g.mu.Unlock()
		refresh()
	}()
}

func messageBox(s string) {
	t, _ := syscall.UTF16PtrFromString("MiniLauncher")
	m, _ := syscall.UTF16PtrFromString(s)
	pMessageBox.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x10)
}

func runGUI() {
	exe, _ := os.Executable()
	g.base = filepath.Dir(exe)
	g.dados = filepath.Join(g.base, "dados")
	os.MkdirAll(g.dados, 0755)
	captureStdout()
	initState()

	hinst, _, _ := pGetModuleHandle.Call(0)
	cls, _ := syscall.UTF16PtrFromString("MiniLauncherWnd")
	cur, _, _ := pLoadCursor.Call(0, 32512)
	var wc wndClassEx
	wc.Size = uint32(unsafe.Sizeof(wc))
	wc.WndProc = syscall.NewCallback(wndProc)
	wc.Instance = hinst
	wc.Cursor = cur
	wc.ClassName = cls
	if a, _, _ := pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); a == 0 {
		messageBox("Nao foi possivel registrar a janela.")
		return
	}

	style := uintptr(0x00CA0000) // titulo + menu de sistema + minimizar, sem redimensionar
	wr := winRect{0, 0, winW, winH}
	pAdjustWindowRect.Call(uintptr(unsafe.Pointer(&wr)), style, 0)
	ww, hh := int(wr.R-wr.L), int(wr.B-wr.T)
	sw, _, _ := pGetSystemMetrics.Call(0)
	sh, _, _ := pGetSystemMetrics.Call(1)
	x, y := (int(sw)-ww)/2, (int(sh)-hh)/2
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	title, _ := syscall.UTF16PtrFromString("MiniLauncher")
	hwnd, _, _ := pCreateWindowEx.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)), style,
		u(x), u(y), u(ww), u(hh), 0, 0, hinst, 0)
	if hwnd == 0 {
		messageBox("Nao foi possivel criar a janela.")
		return
	}
	g.hwnd = hwnd
	g.fTitle = mkFont(26, true)
	g.fH = mkFont(15, true)
	g.fN = mkFont(16, false)
	g.fS = mkFont(13, false)
	pSetTimer.Call(hwnd, 1, 500, 0)
	pShowWindow.Call(hwnd, 5)
	pUpdateWindow.Call(hwnd)
	startLoading()

	var m winMsg
	for {
		rv, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(rv) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}
