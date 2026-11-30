package voice

import (
	"fmt"
	"strings"
)

// 審核畫面用的 unified diff:自己寫的小實作(行為單位、前後各 3 行脈絡),不依賴外部套件。
// 前後共同的開頭與結尾先剪掉,剩下的中間段用 LCS;中間段太大(格數超過 maxLCSCells)就整段當作「全刪再全加」,不會算很久。
// 輸出有上限(行數與位元組),超過就截斷並標記。

const (
	diffContext  = 3
	maxLCSCells  = 4_000_000
	maxDiffLines = 1500
	maxDiffBytes = 96 << 10
)

type diffOp struct {
	kind byte // ' ' 相同、'-' 刪、'+' 加
	text string
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// diffOps 兩邊的行 → 編輯序列
func diffOps(a, b []string) []diffOp {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	ma, mb := a[pre:len(a)-suf], b[pre:len(b)-suf]
	var ops []diffOp
	for _, l := range a[:pre] {
		ops = append(ops, diffOp{' ', l})
	}
	ops = append(ops, lcsOps(ma, mb)...)
	for _, l := range a[len(a)-suf:] {
		ops = append(ops, diffOp{' ', l})
	}
	return ops
}

func lcsOps(a, b []string) []diffOp {
	var ops []diffOp
	if len(a) == 0 || len(b) == 0 || len(a)*len(b) > maxLCSCells {
		for _, l := range a {
			ops = append(ops, diffOp{'-', l})
		}
		for _, l := range b {
			ops = append(ops, diffOp{'+', l})
		}
		return ops
	}
	// t[i][j] = a[i:] 與 b[j:] 的最長共同子序列長度
	t := make([][]int32, len(a)+1)
	for i := range t {
		t[i] = make([]int32, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				t[i][j] = t[i+1][j+1] + 1
			} else {
				t[i][j] = max(t[i+1][j], t[i][j+1])
			}
		}
	}
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			ops = append(ops, diffOp{' ', a[i]})
			i, j = i+1, j+1
		case t[i+1][j] >= t[i][j+1]:
			ops = append(ops, diffOp{'-', a[i]})
			i++
		default:
			ops = append(ops, diffOp{'+', b[j]})
			j++
		}
	}
	for ; i < len(a); i++ {
		ops = append(ops, diffOp{'-', a[i]})
	}
	for ; j < len(b); j++ {
		ops = append(ops, diffOp{'+', b[j]})
	}
	return ops
}

// unifiedDiff before → after 的 unified diff(沒有檔頭,只有 @@ 區塊);沒有差異回空字串。截斷時 truncated = true
func unifiedDiff(before, after string) (diff string, truncated bool) {
	ops := diffOps(splitLines(before), splitLines(after))
	// 有變動的位置,往前後各延伸 diffContext 行就是要顯示的範圍
	show := make([]bool, len(ops))
	for i, o := range ops {
		if o.kind == ' ' {
			continue
		}
		for k := max(0, i-diffContext); k <= min(len(ops)-1, i+diffContext); k++ {
			show[k] = true
		}
	}
	var sb strings.Builder
	lines, aLine, bLine := 0, 1, 1
	for i := 0; i < len(ops); {
		if !show[i] {
			if ops[i].kind != '+' {
				aLine++
			}
			if ops[i].kind != '-' {
				bLine++
			}
			i++
			continue
		}
		end := i
		aN, bN := 0, 0
		for end < len(ops) && show[end] {
			if ops[end].kind != '+' {
				aN++
			}
			if ops[end].kind != '-' {
				bN++
			}
			end++
		}
		fmt.Fprintf(&sb, "@@ -%d,%d +%d,%d @@\n", aLine, aN, bLine, bN)
		for _, o := range ops[i:end] {
			if lines >= maxDiffLines || sb.Len() >= maxDiffBytes {
				return sb.String(), true
			}
			sb.WriteByte(o.kind)
			sb.WriteString(o.text)
			sb.WriteByte('\n')
			lines++
		}
		aLine, bLine = aLine+aN, bLine+bN
		i = end
	}
	return sb.String(), false
}
