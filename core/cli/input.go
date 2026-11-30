package cli

// input.go 互動輸入:確認字串、帳號、密碼(密碼只從終端機的隱藏輸入或標準輸入讀,不收旗標與環境變數,也不印出來)

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// maxInputLine 一行輸入的上限
const maxInputLine = 4 << 10

// readLine 從標準輸入讀一行(不含換行)。一次讀一個位元組、不緩衝,後面的行留給下一次讀;什麼都沒讀到就結束是錯誤
func readLine(in io.Reader) (string, error) {
	var line []byte
	b := make([]byte, 1)
	for len(line) < maxInputLine {
		n, err := in.Read(b)
		if n > 0 {
			if b[0] == '\n' {
				return strings.TrimSuffix(string(line), "\r"), nil
			}
			line = append(line, b[0])
		}
		if errors.Is(err, io.EOF) && len(line) > 0 {
			return strings.TrimSuffix(string(line), "\r"), nil
		}
		if err != nil {
			return "", errors.New("沒有讀到輸入")
		}
	}
	return "", errors.New("輸入太長")
}

// prompt 印提示後讀一行
func prompt(out io.Writer, label string) (string, error) {
	fmt.Fprint(out, label)
	return readLine(os.Stdin)
}

// promptSecret 讀密碼:標準輸入是終端機就隱藏輸入,否則(管線)讀一行
func promptSecret(out io.Writer, label string) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return prompt(out, label)
	}
	fmt.Fprint(out, label)
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(out)
	if err != nil {
		return "", errors.New("讀不到密碼")
	}
	return string(b), nil
}
