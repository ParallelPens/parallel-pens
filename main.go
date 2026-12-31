package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

const version = "0.2.0-rc.5"
const help = `Parallel Pens
  setup [--migrate]    Interactive setup, no model calls
  install codex|claude|antigravity ... [--link] [--migrate] [--codex-plan] [--codex-review]
      [--trust-full-access | --disable-full-access]
      [--trust-claude-code | --no-trust-claude-code]
  update [--trust-full-access | --disable-full-access]
      [--trust-claude-code | --no-trust-claude-code]
  rollback | uninstall | version
  sandbox claude [--remove]       Let Claude Code's shell sandbox run plans and reviews
  doctor                          Offline installation, client and permission checks
  doctor --online [CLIENT]        Check sign-in and model catalogs without model calls
  doctor --live HOST PEER --allow-billing    One synthetic plan request to PEER
  verify BINARY PUBLIC_KEY_HEX SIGNATURE_FILE
  parse|propose --host HOST --shortcut MESSAGE
  prepare --host HOST --shortcut SHORTCUT [--summary] [--desktop] < request.json
  material|status|prefetch|first|discuss|rank|score|metrics|finish --run ID
  benchmarks planning|code-review|other-review [--families NAME ...]
  serve plan|review
On macOS, --desktop selects a one-use window for scope and transfer approval.
Otherwise use a trusted terminal or a host-native approval.
Full access is opt-in. With --trust-full-access the agent can read scoped files
and send potentially billed plans and reviews without Parallel Pens prompts.
Use --disable-full-access to revoke that trust. Host restrictions still apply.
With --trust-claude-code this applies to every Claude Code chat instead.`

func input(file string, target any) error {
	src := os.Stdin
	if file != "" {
		st, err := os.Lstat(file)
		if err != nil || !st.Mode().IsRegular() || !private(file, st) {
			return errors.New("use a private regular file")
		}
		src, err = os.Open(file)
		if err != nil {
			return err
		}
		defer src.Close()
	}
	data, err := io.ReadAll(io.LimitReader(src, 4<<20))
	if err != nil || len(data) >= 4<<20 || !utf8.Valid(data) {
		return errors.New("invalid or oversized input")
	}
	return decode(data, target)
}

// The user saw the request and said no, which is final. Failing to ask is not a
// refusal. The request stays unsent and still needs its own approval.
var errDeclined = errors.New("blocked by user, nothing sent")

var openTerminal = func() (io.ReadCloser, io.WriteCloser, error) {
	in, err := os.Open(tty)
	if err != nil {
		return nil, nil, err
	}
	output := tty
	if suffix != "" {
		output = "CONOUT$"
	}
	out, err := os.OpenFile(output, os.O_WRONLY, 0)
	if err != nil {
		in.Close()
		return nil, nil, err
	}
	return in, out, nil
}

func noTerminal() error {
	hint := "Run this command in your own terminal"
	if runtime.GOOS == "darwin" {
		hint = "Add --desktop to approve in a window, or run this command in your own terminal"
	}
	return errors.New("no terminal to ask for approval, nothing sent. " + hint)
}

// Never read consent from the JSON request, a command line switch or a file.
// This terminal flow is for a user-run CLI, not full-access agents.
func confirm(description string) error {
	if access() != prompted {
		return errBlocked
	}
	in, out, err := openTerminal()
	if err != nil {
		return noTerminal()
	}
	defer in.Close()
	defer out.Close()
	code := token()[:8]
	if _, err = fmt.Fprintf(out, "\nParallel Pens · %s\nNot done yet. To approve this once, type %s and press Return.\nPress Return without the code to cancel.\n> ", description, code); err != nil {
		return noTerminal()
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != code {
		return errDeclined
	}
	return nil
}
func cli(args []string) (any, error) {
	if len(args) == 0 {
		return help, nil
	}
	action := args[0]
	if len(args) == 2 && helpFlag(args[1]) && action != "setup" {
		return commandHelp(action)
	}
	switch action {
	case "-h", "--help", "help":
		return help, nil
	case "--version", "version":
		return version, nil
	case "verify":
		return verifyFile(args[1:])
	case "setup":
		if len(args) == 2 && helpFlag(args[1]) {
			return "setup [--migrate]\nSelect hosts and optional services, then review changes. Type TRUST only to allow plans and reviews without extra prompts, in Full access chats or in Claude Code. Use --migrate for recognized Python installations. Use install for scripting.", nil
		}
		return setup(os.Stdin, os.Stderr, args[1:])
	case "doctor":
		if len(args) == 2 && args[1] == "--check-window" {
			if err := desktopConfirm("Offline window check", "No data will be sent. "+strings.Repeat("sample Δ\n", 25000), true); err != nil {
				return nil, err
			}
			return Object{"preview_constructed": true, "sent": false}, nil
		}
		return diagnostics(args[1:])
	case "install", "rollback", "uninstall", "update":
		return manage(action, args[1:])
	case "sandbox":
		return sandboxCommand(args[1:])
	case "serve":
		if len(args) != 2 {
			return nil, errors.New("select a service")
		}
		return nil, serve(args[1], os.Stdin, os.Stdout)
	case "benchmarks":
		if displayOnly() {
			return nil, errBlocked
		}
		if len(args) < 2 {
			return nil, errors.New("select a task")
		}
		if err := requireState(); err != nil {
			return nil, err
		}
		fam := args[2:]
		if len(fam) > 0 && fam[0] == "--families" {
			fam = fam[1:]
		}
		return benchmarks(args[1], fam)
	}
	if _, err := commandHelp(action); err != nil {
		return nil, err
	}
	fs := flag.NewFlagSet(action, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	host := fs.String("host", "", "host")
	shortcut := fs.String("shortcut", "", "latest message")
	file := fs.String("input-file", "", "private JSON file")
	desktop := fs.Bool("desktop", false, "request interactive Mac approval")
	summary := fs.Bool("summary", false, "summary only")
	id := fs.String("run", "", "run id")
	if err := fs.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
		return commandHelp(action)
	} else if err != nil {
		return nil, fmt.Errorf("invalid flags: %w. See %s --help", err, action)
	} else if len(fs.Args()) != 0 {
		return nil, fmt.Errorf("invalid flags: unexpected text after them. Quote a message as one argument. See %s --help", action)
	}
	read := func(target any) error {
		if err := input(*file, target); err != nil {
			return fmt.Errorf("%w. See %s --help", err, action)
		}
		return nil
	}
	decision := currentAccess()
	authorize := func(title string, data any) error {
		if decision != currentAccess() || decision.mode == accessBlocked {
			return errBlocked
		}
		if decision.mode == delegated {
			if *desktop {
				return errors.New("desktop approval conflicts with trusted Full access")
			}
			return nil
		}
		b, err := json.MarshalIndent(data, "", "  ")
		if err != nil {
			return err
		}
		if *desktop {
			return desktopConfirm(title, string(b), false)
		}
		return confirm(title + "\n" + string(b))
	}
	if action == "propose" {
		c, err := propose(*host, *shortcut)
		if errors.Is(err, errCommand) {
			return nil, refusal(*host, *shortcut)
		}
		return c, err
	}
	if action == "parse" || action == "prepare" {
		c, err := parse(*host, *shortcut)
		if err != nil {
			return nil, refusal(*host, *shortcut)
		}
		if action == "parse" {
			return c, nil
		}
		if decision.mode == accessBlocked || decision != currentAccess() || (decision.session != "" && c.Host != "antigravity") {
			return nil, errBlocked
		}
		if err = requireState(); err != nil {
			return nil, err
		}
		var in Input
		if err = read(&in); err != nil {
			return nil, err
		}
		if in.Files != nil {
			wd, err := os.Getwd()
			if err != nil {
				return nil, err
			}
			if err = authorize("Read selected Git evidence locally?", Object{"repo": wd, "command": c.Shortcut, "base": in.Base, "files": in.Files, "source_dirs": in.Dirs}); err != nil {
				return nil, err
			}
		}
		r, err := prepare(c, in)
		if err != nil {
			return nil, err
		}
		out := r.summary()
		if !*summary {
			out["material"] = r.material()
		}
		if notes := r.keyWarnings(); notes != nil {
			out["warnings"] = notes
		}
		return out, nil
	}
	if err := requireState(); err != nil {
		return nil, err
	}
	if action == "finish" {
		return Object{"closed": true}, finishRun(*id)
	}
	r, done, err := openRun(*id)
	if action == "status" && errors.Is(err, errBusy) {
		return progress(*id), nil
	}
	if err != nil {
		return nil, err
	}
	defer done()
	switch action {
	case "material":
		return r.material(), nil
	case "metrics":
		return r.metrics()
	case "status":
		if r.Draft == nil {
			out := r.summary()
			if len(r.Stages) > 0 {
				out["delivery"] = r.redacted()["delivery"]
			}
			return out, nil
		}
		return r.redacted(), nil
	}
	if displayOnly() {
		return nil, errBlocked
	}
	var in Submission
	if action != "prefetch" {
		if err = read(&in); err != nil {
			return nil, err
		}
	}
	engine := production()
	preview, err := engine.preview(r, action, in)
	if err != nil {
		return nil, err
	}
	if len(preview.Calls) > 0 {
		if err = authorize("Send these requests? Usage may be billed.", preview); err != nil {
			if errors.Is(err, errDeclined) || errors.Is(err, errBlocked) {
				err = errors.Join(err, r.block(preview))
			}
			return nil, err
		}
		err = engine.dispatch(r, preview, preview.Digest)
		// Early answers stay hidden until the host draft is saved.
		if err != nil && (action == "prefetch" || !errors.Is(err, errUnsaved)) {
			return nil, err
		}
	}
	value, failed := r.result(action)
	if failed != nil {
		return nil, errors.Join(err, failed)
	}
	return value, err
}
func main() {
	value, err := cli(os.Args[1:])
	if err != nil {
		// Paid answers go to standard output even if saving them failed.
		if errors.Is(err, errUnsaved) && value != nil {
			_ = json.NewEncoder(os.Stdout).Encode(value)
		}
		fmt.Fprintln(os.Stderr, filepath.Base(os.Args[0])+" error:", err)
		os.Exit(1)
	}
	if value != nil {
		if s, ok := value.(string); ok {
			fmt.Println(s)
		} else {
			encoder := json.NewEncoder(os.Stdout)
			if st, e := os.Stdout.Stat(); e == nil && st.Mode()&os.ModeCharDevice != 0 && len(os.Args) > 1 {
				switch os.Args[1] {
				case "setup":
					// The wizard already printed a readable summary. Keep JSON
					// for pipelines and unexpected recovery receipts.
					if receipt, ok := value.(Object); ok && receipt["executable"] != nil {
						return
					}
				case "doctor":
					encoder.SetIndent("", "  ")
				}
			}
			if err = encoder.Encode(value); err != nil {
				os.Exit(1)
			}
		}
	}
}
