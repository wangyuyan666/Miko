package cli

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	ansiReset   = "\033[0m"
	ansiBold    = "\033[1m"
	ansiDim     = "\033[2m"
	ansiRed     = "\033[31m"
	ansiGreen   = "\033[32m"
	ansiYellow  = "\033[33m"
	ansiBlue    = "\033[34m"
	ansiMagenta = "\033[35m"
	ansiCyan    = "\033[36m"
	ansiWhite   = "\033[97m"
)

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func colorEnabled() bool {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	return true
}

func style(code, s string) string {
	if !colorEnabled() {
		return s
	}
	return code + s + ansiReset
}

func cBold(s string) string   { return style(ansiBold+ansiWhite, s) }
func cCyan(s string) string   { return style(ansiCyan, s) }
func cCyanB(s string) string  { return style(ansiBold+ansiCyan, s) }
func cGreen(s string) string  { return style(ansiGreen, s) }
func cGreenB(s string) string { return style(ansiBold+ansiGreen, s) }
func cRed(s string) string    { return style(ansiRed, s) }
func cYellow(s string) string { return style(ansiYellow, s) }
func cDim(s string) string    { return style(ansiDim, s) }

func visibleLen(s string) int {
	plain := ansiRe.ReplaceAllString(s, "")
	return utf8.RuneCountInString(plain)
}

func padRight(s string, width int) string {
	n := visibleLen(s)
	if n >= width {
		return s
	}
	return s + strings.Repeat(" ", width-n)
}

func printBox(width int, lines []string) {
	inner := width - 2
	border := cDim
	fmt.Println()
	fmt.Println(border("╭" + strings.Repeat("─", inner) + "╮"))
	for _, line := range lines {
		padded := padRight(" "+line, inner)
		fmt.Println(border("│") + padded + border("│"))
	}
	fmt.Println(border("╰" + strings.Repeat("─", inner) + "╯"))
}

func printDivider(width int) {
	fmt.Println(cDim(strings.Repeat("─", width)))
}

func printMenuItem(num, title, desc string) {
	numStr := cCyanB(fmt.Sprintf("%2s", num))
	if num == "0" {
		numStr = cDim(fmt.Sprintf("%2s", num))
	}
	if desc == "" {
		fmt.Printf("  %s  %s\n", numStr, cBold(title))
		return
	}
	styledDesc := desc
	if !strings.Contains(desc, "\033[") {
		styledDesc = cDim(desc)
	}
	fmt.Printf("  %s  %s  %s\n", numStr, padRight(cBold(title), 24), styledDesc)
}

func printSubHeader(title, meta string) {
	fmt.Println()
	if meta != "" {
		fmt.Printf("  %s  %s\n", cCyanB("▸ "+title), cDim(meta))
	} else {
		fmt.Printf("  %s\n", cCyanB("▸ "+title))
	}
	printDivider(58)
}

func badgeOnOff(on bool) string {
	if on {
		return cGreenB("● ON")
	}
	return cDim("○ OFF")
}

func dotStatus(ok bool, text string) string {
	if ok {
		return cGreen("● ") + text
	}
	return cRed("● ") + cDim(text)
}

func printErr(err error) {
	fmt.Printf("\n  %s %s\n", cRed("✖"), err.Error())
}
