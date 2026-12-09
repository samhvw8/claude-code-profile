package migration

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

type ClaudeProcess struct {
	PID       int
	ConfigDir string
	EnvKnown  bool
}

type AgyProcess struct {
	PID        int
	AppDataDir string
	ArgsKnown  bool
}

type ProcessLister interface {
	ClaudeProcesses() ([]ClaudeProcess, error)
	AgyProcesses() ([]AgyProcess, error)
}

func NewProcessLister() ProcessLister {
	switch runtime.GOOS {
	case "darwin":
		return newSysctlLister()
	case "linux":
		return procLister{root: "/proc"}
	}
	return nil
}

var jsRuntime = regexp.MustCompile(`^(node|nodejs|bun|deno)[0-9.]*$`)

func isClaudeProcess(execPath string, argv []string) bool {
	if strings.Contains(execPath, "/claude/versions/") || strings.Contains(execPath, "/installs/claude/") {
		return true
	}
	if len(argv) == 0 {
		return false
	}
	if filepath.Base(argv[0]) == "env" {
		var words []string
		for _, a := range argv[1:] {
			if v, ok := strings.CutPrefix(a, "--split-string="); ok {
				a = v
			}
			words = append(words, strings.Fields(a)...)
		}
		for i := range words {
			if isClaudeArgv(words[i:]) {
				return true
			}
		}
		return false
	}
	return isClaudeArgv(argv)
}

func isClaudeArgv(argv []string) bool {
	if filepath.Base(argv[0]) == "claude" {
		return true
	}
	if !jsRuntime.MatchString(filepath.Base(argv[0])) {
		return false
	}
	for _, a := range argv[1:] {
		if filepath.Base(a) == "claude" || strings.Contains(a, "@anthropic-ai/claude-code") {
			return true
		}
	}
	return false
}

func mayBeClaude(comm string) bool { return comm == "claude" || jsRuntime.MatchString(comm) }
func mayBeAgy(comm string) bool    { return comm == "agy" || strings.HasPrefix(comm, "antigravity") }

func appDataDirOf(argv []string) (string, bool) {
	if len(argv) < 2 {
		return "", false
	}
	args := argv[1:]
	val, found := "", false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if v, ok := strings.CutPrefix(a, "--app_data_dir="); ok {
			val, found = v, true
		} else if v, ok := strings.CutPrefix(a, "-app_data_dir="); ok {
			val, found = v, true
		} else if (a == "--app_data_dir" || a == "-app_data_dir") && i+1 < len(args) {
			i++
			val, found = args[i], true
		}
	}
	return val, found
}

func configDirOf(env []string) string {
	dir := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "CLAUDE_CONFIG_DIR="); ok {
			dir = v
		}
	}
	return dir
}

type procEntry struct {
	pid  int
	comm string
}

var errProcessGone = errors.New("process exited")

type sysctlLister struct {
	procs    func() ([]procEntry, error)
	procargs func(pid int) ([]byte, error)
}

type sysctlProc struct {
	pid        int
	comm, exec string
	argv, env  []string
	readable   bool
}

func (l sysctlLister) read() ([]sysctlProc, error) {
	entries, err := l.procs()
	if err != nil {
		return nil, err
	}
	var out []sysctlProc
	for _, e := range entries {
		if e.pid <= 0 {
			continue
		}
		buf, err := l.procargs(e.pid)
		if errors.Is(err, errProcessGone) {
			continue
		}
		p := sysctlProc{pid: e.pid, comm: e.comm}
		if err == nil {
			p.exec, p.argv, p.env, err = parseProcargs2(buf)
		}
		p.readable = err == nil
		out = append(out, p)
	}
	return out, nil
}

func (l sysctlLister) ClaudeProcesses() ([]ClaudeProcess, error) {
	procs, err := l.read()
	if err != nil {
		return nil, err
	}
	var out []ClaudeProcess
	for _, p := range procs {
		if !p.readable {
			if mayBeClaude(p.comm) {
				out = append(out, ClaudeProcess{PID: p.pid})
			}
			continue
		}
		if isClaudeProcess(p.exec, p.argv) {
			out = append(out, ClaudeProcess{PID: p.pid, ConfigDir: configDirOf(p.env), EnvKnown: true})
		}
	}
	return out, nil
}

func (l sysctlLister) AgyProcesses() ([]AgyProcess, error) {
	procs, err := l.read()
	if err != nil {
		return nil, err
	}
	var out []AgyProcess
	for _, p := range procs {
		if !p.readable {
			if mayBeAgy(p.comm) {
				out = append(out, AgyProcess{PID: p.pid})
			}
			continue
		}
		if dir, ok := appDataDirOf(p.argv); ok {
			out = append(out, AgyProcess{PID: p.pid, AppDataDir: dir, ArgsKnown: true})
		}
	}
	return out, nil
}

func parseProcargs2(buf []byte) (execPath string, argv, env []string, err error) {
	if len(buf) < 4 {
		return "", nil, nil, fmt.Errorf("procargs2: short buffer")
	}
	argc := int(binary.NativeEndian.Uint32(buf[:4]))
	rest := buf[4:]
	i := bytes.IndexByte(rest, 0)
	if i < 0 {
		return "", nil, nil, fmt.Errorf("procargs2: no exec path")
	}
	execPath = string(rest[:i])
	rest = bytes.TrimLeft(rest[i:], "\x00")
	next := func() (string, bool) {
		if len(rest) == 0 {
			return "", false
		}
		if j := bytes.IndexByte(rest, 0); j >= 0 {
			s := string(rest[:j])
			rest = rest[j+1:]
			return s, true
		}
		s := string(rest)
		rest = nil
		return s, true
	}
	for range argc {
		s, ok := next()
		if !ok {
			return "", nil, nil, fmt.Errorf("procargs2: %d of %d arguments", len(argv), argc)
		}
		argv = append(argv, s)
	}
	for {
		s, ok := next()
		if !ok || s == "" {
			break
		}
		env = append(env, s)
	}
	return execPath, argv, env, nil
}

type procLister struct{ root string }

type procCmdline struct {
	pid       int
	dir       string
	argv      []string
	readable  bool
	comm      string
	commKnown bool
}

func (l procLister) read() ([]procCmdline, error) {
	entries, err := os.ReadDir(l.root)
	if err != nil {
		return nil, err
	}
	var out []procCmdline
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := filepath.Join(l.root, e.Name())
		cmdline, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			comm, cerr := os.ReadFile(filepath.Join(dir, "comm"))
			out = append(out, procCmdline{pid: pid, dir: dir, comm: strings.TrimSpace(string(comm)), commKnown: cerr == nil})
			continue
		}
		if len(cmdline) == 0 {
			continue
		}
		out = append(out, procCmdline{pid: pid, dir: dir, readable: true,
			argv: strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")})
	}
	return out, nil
}

func (l procLister) ClaudeProcesses() ([]ClaudeProcess, error) {
	cmds, err := l.read()
	if err != nil {
		return nil, err
	}
	var procs []ClaudeProcess
	for _, c := range cmds {
		if !c.readable {
			if !c.commKnown || mayBeClaude(c.comm) {
				procs = append(procs, ClaudeProcess{PID: c.pid})
			}
			continue
		}
		exe, _ := os.Readlink(filepath.Join(c.dir, "exe"))
		if !isClaudeProcess(exe, c.argv) {
			continue
		}
		environ, err := os.ReadFile(filepath.Join(c.dir, "environ"))
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			procs = append(procs, ClaudeProcess{PID: c.pid})
		default:
			procs = append(procs, ClaudeProcess{PID: c.pid, ConfigDir: configDirOf(strings.Split(string(environ), "\x00")), EnvKnown: true})
		}
	}
	return procs, nil
}

func (l procLister) AgyProcesses() ([]AgyProcess, error) {
	cmds, err := l.read()
	if err != nil {
		return nil, err
	}
	var procs []AgyProcess
	for _, c := range cmds {
		if !c.readable {
			if !c.commKnown || mayBeAgy(c.comm) {
				procs = append(procs, AgyProcess{PID: c.pid})
			}
			continue
		}
		if appDir, ok := appDataDirOf(c.argv); ok {
			procs = append(procs, AgyProcess{PID: c.pid, AppDataDir: appDir, ArgsKnown: true})
		}
	}
	return procs, nil
}
