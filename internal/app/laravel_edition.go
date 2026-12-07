package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"phlo/internal/errs"
	"phlo/internal/laravel"
	phloruntime "phlo/internal/runtime"
	"phlo/internal/site"
	"phlo/internal/terminal"
)

// laravelEdition is one of the Laravel for Go and Laravel for Rust beta frameworks. Laravel for PHP
// keeps its own Composer flow (laravelCommand).
type laravelEdition struct {
	Key   string
	Label string
	Flag  string
	// Tool is the toolchain kind and Check the program that proves a system install.
	Tool  string
	Check string
	// Min is the oldest compiler the framework supports.
	Min string
	// NeedsMinGW is set when the Windows build needs MinGW binutils (dlltool and as) on PATH. Rust's
	// GNU toolchain links plain crates with its own linker, but crates such as getrandom and
	// windows-sys (every Laravel for Rust app) call dlltool, and Rust ships it without `as`.
	NeedsMinGW bool
}

var laravelEditions = map[string]laravelEdition{
	"go":   {Key: "go", Label: "Laravel for Go", Flag: "--go", Tool: "go", Check: "go", Min: "1.27"},
	"rust": {Key: "rust", Label: "Laravel for Rust", Flag: "--rust", Tool: "rust", Check: "cargo", Min: "1.99", NeedsMinGW: true},
}

// lookPath finds a program on the PATH Phlo itself runs with. Tests replace it.
var lookPath = exec.LookPath

// hasTool reports whether kind is installed under runtime/ or the program is on the system PATH.
func (a *App) hasTool(kind, program string) bool {
	if _, _, err := a.toolExe(kind); err == nil {
		return true
	}
	_, err := lookPath(program)
	return err == nil
}

// laravelAppName is the folder `laravel new` creates inside the project folder. The CLI accepts a
// letter first, then letters, digits, hyphens, and underscores.
func laravelAppName(account, target string) string {
	name := account
	if target != site.PublicRoot && target != "" {
		name = target
	}
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := b.String()
	if out == "" || out[0] < 'a' || out[0] > 'z' {
		out = "app-" + out
	}
	return strings.TrimRight(out, "-")
}

// laravelEditionShell prepares the Terminal that creates a Laravel for Go or Rust app with
// `laravel new {name} --go|--rust`. The CLI only makes a new folder named {name}, so it runs in a
// staging folder under var/ and the finished tree is moved into the project folder. The app keeps
// its {name} (the Go module or Cargo package name) and ends up directly in the project folder.
func (a *App) laravelEditionShell(edition laravelEdition, dir, account, target string) ([]string, string, error) {
	var missing []string
	needs := []struct{ kind, program string }{
		{edition.Tool, edition.Check}, {"node", "node"}, {"laravel", "laravel"},
	}
	if edition.NeedsMinGW && runtime.GOOS == "windows" {
		needs = append(needs, struct{ kind, program string }{"gcc", "dlltool"})
	}
	for _, item := range needs {
		if !a.hasTool(item.kind, item.program) {
			missing = append(missing, phloruntime.ToolLabel(item.kind))
		}
	}
	if len(missing) > 0 {
		return nil, "", errs.New(edition.Label + " needs " + strings.Join(missing, ", ") + ". Download the missing toolchains under Settings, Toolchains.")
	}
	if version, _, err := a.toolExe(edition.Tool); err == nil && phloruntime.CompareVersions(version, edition.Min) < 0 {
		return nil, "", errs.New(edition.Label + " needs " + phloruntime.ToolLabel(edition.Tool) + " " + edition.Min + " or newer. The selected build is " + version + ".")
	}
	if _, err := lookPath("git"); err != nil {
		return nil, "", errs.New(edition.Label + " needs Git, and Phlo does not install it. Install Git, then open this Terminal again.")
	}
	name := laravelAppName(account, target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, "", err
	}
	// The app goes into this folder itself, so it must be empty. Phlo's placeholder index.php is removed.
	if err := laravel.Prepare(dir); err != nil {
		return nil, "", errs.New(dir + " already has files. " + edition.Label + " puts the app in this folder, so move those files out first.")
	}
	staging := filepath.Join(a.Layout.Var(), "laravel-new", shellToken(account)+"-"+shellToken(target))
	if err := os.RemoveAll(staging); err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return nil, "", err
	}
	tools := a.toolchains(false)
	tools.Banner = append(tools.Banner,
		"Creating "+edition.Label+" app "+name+" in this folder",
		"The CLI builds it in a staging folder, then moves it here. When it finishes run laravel dev. Then use the App button on the project card with port 8000.")
	tools.Run = laravelMoveRun(edition, staging, dir, name)

	if runtime.GOOS != "windows" {
		return terminal.UnixProjectCommand("", "", "", tools), name, nil
	}
	if err := os.MkdirAll(a.Layout.Run(), 0o755); err != nil {
		return nil, "", err
	}
	script := filepath.Join(a.Layout.Run(), "laravel-"+edition.Key+"-"+shellToken(account)+"-"+shellToken(target)+".cmd")
	if err := os.WriteFile(script, []byte(terminal.WindowsProjectScript(dir, "", "", "", tools)), 0o644); err != nil {
		return nil, "", err
	}
	return []string{script}, name, nil
}

// laravelMoveRun is the command line the Terminal runs: create the app in the staging folder, empty
// the project folder (it was checked empty), move the new app folder into its place, then open it.
// rmdir only removes an empty folder, so a file that appears in the meantime stops the chain.
func laravelMoveRun(edition laravelEdition, staging, dir, name string) string {
	app := filepath.Join(staging, name)
	if runtime.GOOS == "windows" {
		return "cd /d \"" + staging + "\" && laravel new " + name + " " + edition.Flag +
			" && cd /d \"" + staging + "\" && rmdir \"" + dir + "\" && move \"" + app + "\" \"" + dir + "\"" +
			" && cd /d \"" + dir + "\" && rmdir \"" + staging + "\""
	}
	return "cd " + laravelQuote(staging) + " && laravel new " + name + " " + edition.Flag +
		" && rmdir " + laravelQuote(dir) + " && mv " + laravelQuote(app) + " " + laravelQuote(dir) +
		" && cd " + laravelQuote(dir) + " && rmdir " + laravelQuote(staging)
}

// laravelQuote wraps a path for a POSIX shell.
func laravelQuote(path string) string {
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}
