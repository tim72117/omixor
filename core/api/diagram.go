package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"omixor-core/httperr"
	"omixor-core/model"
	"omixor-core/service"
	"omixor-core/tools/flowchart"
	"omixor-core/tools/wireframe"
)

// diagramRoutes 文件櫃顯示圖表區塊用的渲染(```wireframe、```flowchart、flowchart 語法的 ```mermaid):
//
//	POST /api/orgs/{org}/diagram/render   {kind: wireframe|flowchart|mermaid, spec: 字串或物件} → {result: {svg, width, height, warnings}} 或 {result: {error}}
//
// 渲染是純函式(core/tools/wireframe、flowchart,和 MCP 的 wireframe_render、flowchart_render 同一套),不讀寫任何資料;
// 要登入、而且是這個組織的成員(組織隔離和其他讀取路由一致)。描述有錯回 {result: {error}} 而不是 HTTP 錯誤(畫面在圖的位置顯示訊息)。
// 畫面一律用 <img src="data:image/svg+xml,…"> 顯示(img 裡的 SVG 不會執行腳本、不載入外部資源),不要直接塞進 DOM。
//
// 防濫用:請求內容上限 diagramMaxBody;渲染逾時 diagramTimeout;同時渲染的上限 diagramSlots(滿了 429);
// 渲染器本身另有節點、邊、巢狀深度的上限。沒有另外的每人頻率限制:一份文件可能一次畫很多張圖,固定視窗的頻率限制會誤擋正常使用,
// 這幾個上限已經限制了單次與同時的成本。

const (
	diagramMaxBody = 256 << 10
	diagramTimeout = 5 * time.Second
	diagramSlots   = 4
)

// 同時渲染的名額(滿了不排隊,直接 429)
var diagramSem = make(chan struct{}, diagramSlots)

var (
	errDiagramTooLarge = &service.Error{Code: 413, Msg: "圖表描述太大"}
	errDiagramBusy     = &service.Error{Code: 429, Msg: "圖表渲染忙碌中,請稍後再試"}
)

func (a *API) diagramRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/orgs/{org}/diagram/render", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		if err := a.Svc.CheckDiagramRender(p, r.PathValue("org")); err != nil {
			reply(w, nil, err)
			return
		}
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, diagramMaxBody))
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			reply(w, nil, errDiagramTooLarge)
			return
		}
		var in struct {
			Kind string `json:"kind"`
			Spec any    `json:"spec"`
		}
		if err == nil {
			err = json.Unmarshal(b, &in)
		}
		if err != nil {
			bad(w, err)
			return
		}
		out, err := renderLimited(func() map[string]any { return RenderDiagram(in.Kind, in.Spec) })
		reply(w, out, err)
	}))
}

// renderLimited 在名額與時間限制內跑渲染:名額滿回 429,逾時回 503。
// 逾時只是不再等它(渲染器不能中斷,背景那份算完就丟);它有節點與邊的上限,不會無限跑。渲染器 panic 也不能弄垮伺服器
func renderLimited(fn func() map[string]any) (map[string]any, error) {
	select {
	case diagramSem <- struct{}{}:
	default:
		return nil, errDiagramBusy
	}
	done := make(chan map[string]any, 1)
	go func() {
		defer func() { <-diagramSem }()
		defer func() {
			if rec := recover(); rec != nil {
				httperr.LogMasked("圖表渲染 panic", errors.New("renderer panic"))
				done <- map[string]any{"error": "圖表畫不出來"}
			}
		}()
		done <- fn()
	}()
	select {
	case out := <-done:
		return out, nil
	case <-time.After(diagramTimeout):
		return nil, &service.Error{Code: 503, Msg: "圖表渲染逾時"}
	}
}

// RenderDiagram 把描述畫成 SVG;kind 是 wireframe 或 flowchart(mermaid 視同 flowchart)。
// 描述有錯、種類不支援回 {error}(錯誤訊息經 httperr,不含內部細節)
func RenderDiagram(kind string, spec any) map[string]any {
	var svg string
	var w, h int
	var warns []string
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "wireframe":
		r, err := wireframe.Render(spec)
		if err != nil {
			return map[string]any{"error": httperr.Report("圖表渲染", err).Msg}
		}
		svg, w, h, warns = r.SVG, r.Width, r.Height, r.Warnings
	case "flowchart", "mermaid":
		r, err := flowchart.Render(spec)
		if err != nil {
			return map[string]any{"error": httperr.Report("圖表渲染", err).Msg}
		}
		svg, w, h, warns = r.SVG, r.Width, r.Height, r.Warnings
	default:
		return map[string]any{"error": "不支援的圖表種類(只有 wireframe、flowchart)"}
	}
	return map[string]any{"svg": svg, "width": w, "height": h, "warnings": warns}
}
