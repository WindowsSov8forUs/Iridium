// Package cmdline is what runs a command line at a computer: sh, or on Windows cmd.exe or
// PowerShell, as ir sh, ir cmd and ir ps ask (kumo, 2026-12-08: a Windows computer takes ir cmd or
// ir ps, any other ir sh).
package cmdline

import (
	"encoding/base64"
	"errors"
	"strings"
	"unicode/utf16"
)

// The shells a command line is run by, as api.TermRun.With and wire.RunParams.Shell name them:
// Sh, a POSIX shell (not on Windows); Cmd, cmd.exe; PS, PowerShell (both on Windows only).
const (
	Sh  = "sh"
	Cmd = "cmd"
	PS  = "ps"
)

// Known: with names a shell ("": Sh).
func Known(with string) bool { return with == "" || with == Sh || with == Cmd || with == PS }

// ForWindows: with is a Windows shell (cmd, ps).
func ForWindows(with string) bool { return with == Cmd || with == PS }

var (
	// ErrWindows: sh asked of Windows, which takes cmd or ps.
	ErrWindows = errors.New("a Windows computer runs no sh: cmd or ps")
	// ErrNotWindows: cmd or ps asked of a system that is not Windows, which takes sh.
	ErrNotWindows = errors.New("cmd and ps run on Windows only: sh")
)

// Fits: with ("": sh) is a shell of system goos (runtime.GOOS's names; "": not known, any is).
func Fits(goos, with string) error {
	switch {
	case goos == "":
		return nil
	case goos == "windows" && !ForWindows(with):
		return ErrWindows
	case goos != "windows" && ForWindows(with):
		return ErrNotWindows
	}
	return nil
}

// Windows is the argv that runs line on Windows: by PowerShell (ps; ps names the program, pwsh or
// powershell.exe), else by cmd.exe. PowerShell's: -Command, a script block made of the script
// (Script) as base64, not -EncodedCommand: with its stderr not a console, an encoded command
// writes its errors as CLIXML, and Windows PowerShell 5.1 does so even with -OutputFormat Text
// (otae-1204 on #137, both tried). Nothing in it is quoted by anyone on the way: no space, no ".
func Windows(with, line, ps string) []string {
	if with == PS {
		return []string{ps, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-OutputFormat", "Text", "-Command", Command(line)}
	}
	return []string{"cmd.exe", "/d", "/s", "/c", line}
}

// CmdExeLine is the Windows command line for argv if it is Windows' cmd.exe one (cmd.exe /d /s /c
// line): the line in plain quotes, which /s strips, as cmd.exe reads it. Go's own quoting writes
// a quote in it as \", which cmd.exe does not know (dir "C:\Program Files" breaks); the caller
// sets it as SysProcAttr.CmdLine.
func CmdExeLine(argv []string) (string, bool) {
	if len(argv) != 5 || argv[0] != "cmd.exe" || argv[1] != "/d" || argv[2] != "/s" || argv[3] != "/c" {
		return "", false
	}
	return `cmd.exe /d /s /c "` + argv[4] + `"`, true
}

// The longest line with runs, in UTF-16 units as Windows counts: cmd.exe's own limit; PowerShell's
// line, encoded (Command: the script as base64), under Windows' 32767 for a command line.
const (
	MostCmd = 8191
	MostPS  = 11800
)

// TooLong is the most a line may be when line is longer than with takes on Windows, else 0; n is
// its length as counted.
func TooLong(with, line string) (n, most int) {
	n = len(utf16.Encode([]rune(line)))
	most = MostCmd
	if with == PS {
		most = MostPS
	}
	if n <= most {
		return n, 0
	}
	return n, most
}

// prelude goes before a PowerShell line: what it writes is UTF-8 (to its pipes, and what it pipes
// to a program), as everything read from a computer is taken to be; no progress bars, which come
// out as CLIXML when nobody watches; pwsh's output plain, no ANSI colours ($PSStyle, 7.2 on).
const prelude = "try{[Console]::OutputEncoding=New-Object Text.UTF8Encoding $false}catch{};" +
	"$OutputEncoding=New-Object Text.UTF8Encoding $false;$ProgressPreference='SilentlyContinue';" +
	"if($PSStyle){$PSStyle.OutputRendering='PlainText'}\n"

// coda goes after a PowerShell line, on a line of its own (a # comment ending the line ends
// there): the line's last command failed, the run's exit code is a program's own (cmd /c exit 5:
// 5), else 1. PowerShell's own is 1 whatever the program's. In the script, not after the block:
// $? read after & { } is always true.
const coda = "\nif(-not $?){if($LASTEXITCODE){exit $LASTEXITCODE};exit 1}"

// Script is what PowerShell runs for line: the prelude, the line, the coda.
func Script(line string) string { return prelude + line + coda }

// Command is -Command's argument for line: a script block made of Script(line), carried as
// Encode's base64. A space or " in it would be quoted on the way; there is none.
func Command(line string) string {
	return "&([ScriptBlock]::Create([Text.Encoding]::Unicode.GetString([Convert]::FromBase64String('" + Encode(Script(line)) + "'))))"
}

// Encode is s as base64 of UTF-16LE (as -EncodedCommand takes a script).
func Encode(s string) string {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		b[2*i], b[2*i+1] = byte(c), byte(c>>8)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// Unwrap is Command undone: the script PowerShell runs.
func Unwrap(command string) (string, error) {
	_, b64, ok := strings.Cut(command, "('")
	if b64, _, ok2 := strings.Cut(b64, "')"); ok && ok2 {
		return Decode(b64)
	}
	return "", errors.New("not a cmdline.Command")
}

// Decode is Encode undone.
func Decode(s string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return "", err
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	return string(utf16.Decode(u)), nil
}

// PowerShell is the PowerShell to run: pwsh (PowerShell 7) where look finds it on the PATH, else
// Windows PowerShell, which every Windows has. look gives a program's path, "" if none.
func PowerShell(look func(name string) string) string {
	if look != nil {
		if p := look("pwsh"); p != "" {
			return p
		}
	}
	return "powershell.exe"
}
