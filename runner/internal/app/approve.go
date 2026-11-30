package app

// approve.go 擁有者在這台電腦上的同意:approve(核可角色定義)、start(開始一個等擁有者開始的任務)。
// 兩個指令都先把會進到執行裡的內容印出來,再問一次(--yes 跳過)

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"

	"omixor-core/model"

	"omixor-runner/internal/runner"
)

// printable 別人寫的文字要印到終端機:拿掉控制字元(跳脫序列可以把畫面上的內容蓋掉)
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)) {
			return -1
		}
		return r
	}, s)
}

// confirm 沒有 --yes 就問;只有 y、yes 算同意(讀不到輸入當作不同意)
func (e *env) confirm(question string, yes bool) bool {
	if yes {
		return true
	}
	fmt.Fprintf(e.out, "%s (y/N) ", question)
	line, _ := bufio.NewReader(e.input()).ReadString('\n')
	v := strings.ToLower(strings.TrimSpace(line))
	return v == "y" || v == "yes"
}

// approvalArgs 解析「<目標> [--yes] [--org] [--server]」並連上 server
func (e *env) approvalArgs(name string, args []string) (target string, yes bool, r *runner.Runner, org string, err error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return "", false, nil, "", fmt.Errorf("%s 要先給目標(omixor-runner help)", name)
	}
	var c common
	fs := c.flags(name)
	y := fs.Bool("yes", false, "不詢問")
	if err := fs.Parse(args[1:]); err != nil {
		return "", false, nil, "", err
	}
	h, _, err := e.host(c, true)
	if err != nil {
		return "", false, nil, "", err
	}
	if err := needOrg(h); err != nil {
		return "", false, nil, "", err
	}
	return args[0], *y, runner.New(h, e.deps), h.Org, nil
}

func (e *env) approve(args []string) error {
	id, yes, r, org, err := e.approvalArgs("approve", args)
	if err != nil {
		return err
	}
	g, err := r.Agent(org, id)
	if err != nil {
		return err
	}
	printRole(e.out, g)
	if !e.confirm("以上是這個角色會進到執行裡的定義。核可後,出自你的任務會用這台的工作資料夾/Bash 自動執行。核可?", yes) {
		return errors.New("沒有核可")
	}
	if err := r.ApproveRole(org, g); err != nil {
		return err
	}
	fmt.Fprintf(e.out, "已核可角色 %s 目前的定義(之後定義改過要再核可一次)\n", g.ID)
	return nil
}

func printRole(w io.Writer, g model.Agent) {
	fmt.Fprintf(w, "角色 %s(%s)\n職責:%s\n指示:\n%s\n", printable(g.Name), g.ID, printable(g.Role), printable(g.Instructions))
	for _, rt := range g.Routines {
		state := ""
		if !rt.Enabled {
			state = "(停用)"
		}
		fmt.Fprintf(w, "例行任務:%s %s%s\n%s\n", printable(rt.Title), rt.ScheduleLabel(), state, printable(rt.Instructions))
	}
}

func (e *env) start(args []string) error {
	id, yes, r, org, err := e.approvalArgs("start", args)
	if err != nil {
		return err
	}
	v, err := r.PreviewStart(org, strings.ToUpper(id))
	if err != nil {
		return err
	}
	cfg, err := r.LoadConfig(org)
	if err != nil {
		return err
	}
	w, c := e.out, cfg.Agents[v.Task.AgentID]
	printPreview(w, *v)
	if c.Workdir != "" {
		fmt.Fprintf(w, "這台的權限:工作資料夾 %s,Bash %s\n", c.Workdir, onOffText(c.AllowBash))
		if c.NeedsRoleApproval(v.Agent) {
			fmt.Fprintln(w, "注意:角色定義改過(和這台核可的版本不一樣,或還沒核可),開始前請看過上面的定義")
		}
	}
	if !e.confirm("開始這個任務?(只同意這一次、這份內容)", yes) {
		return errors.New("沒有開始")
	}
	if err := r.ApproveStart(org, *v); err != nil {
		return err
	}
	if _, ok := e.liveState(); ok {
		fmt.Fprintln(w, "已同意,執行中的 runner 下一輪會開始")
	} else {
		fmt.Fprintln(w, "已同意;runner 沒有在執行,24 小時內執行 omixor-runner run 就會開始")
	}
	return nil
}

// printPreview 角色定義與任務、連到的全部內容
func printPreview(w io.Writer, v model.TaskPreview) {
	printRole(w, v.Agent)
	t := v.Task
	fmt.Fprintf(w, "\n任務 %s「%s」 派發者 %s\n", t.ID, printable(t.Title), printable(t.CreatedBy))
	for _, p := range v.Parts {
		by := ""
		if p.Author != "" {
			by = "(" + printable(p.Author) + ")"
		}
		text := printable(p.Text)
		if p.Hidden {
			text = "[你沒有權限看這段內容]"
		}
		fmt.Fprintf(w, "--- %s %s%s\n%s\n", printable(p.Ref), partLabel(p.Kind), by, text)
	}
}

var partLabels = map[string]string{
	model.PartTitle: "標題", model.PartInstructions: "任務說明", model.PartResult: "結果", model.PartNote: "備註", model.PartLink: "相關連結",
	model.PartBody: "內文", model.PartMeta: "欄位", model.PartComment: "留言", model.PartItem: "子項", model.PartDecision: "決定",
	model.PartTimeline: "時間軸", model.PartMessage: "訊息",
}

func partLabel(kind string) string {
	if v, ok := partLabels[kind]; ok {
		return v
	}
	return printable(kind)
}

// printHeld status 指令:開了自動執行但在等擁有者開始的任務
func (e *env) printHeld(ctx context.Context, r *runner.Runner, org string) {
	held, err := r.Held(org)
	if err != nil || len(held) == 0 || ctx.Err() != nil {
		return
	}
	fmt.Fprintln(e.out, "等擁有者開始(omixor-runner start <任務>):")
	for _, h := range held {
		fmt.Fprintf(e.out, "  %s「%s」 角色 %s 派發者 %s %s 起\n      原因:%s\n", h.Task.ID, printable(h.Task.Title), h.Task.AgentID,
			printable(h.Task.CreatedBy), h.Task.CreatedAt.In(time.Local).Format("01-02 15:04"), runner.HoldText(h.Reason))
	}
}
