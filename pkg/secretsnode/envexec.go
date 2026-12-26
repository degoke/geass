package secretsnode

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

const (
	// ExecDir is where an app's pod gets a copy of this binary, to start the app with its sealed secrets as variables.
	ExecDir = "/geass-bin"
	// ExecBinary is the copy's path.
	ExecBinary = ExecDir + "/geass-secrets"
	// InstallExecCommand and ExecCommand are the subcommands that copy the binary and start an app.
	InstallExecCommand = "install-exec"
	ExecCommand        = "exec"
)

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// InstallExec copies the running binary into dir, for an app's container to run.
func InstallExec(dir string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	in, err := os.Open(self)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(filepath.Join(dir, filepath.Base(ExecBinary)), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// SecretsEnv is the environment with each file directly in dir set as a variable named after the file. A sealed value
// replaces a variable of the same name. Files whose names are not variable names are skipped.
func SecretsEnv(dir string, environ []string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !envName.MatchString(name) {
			continue
		}
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		value, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		values[name] = string(value)
	}
	env := make([]string, 0, len(environ)+len(values))
	for _, pair := range environ {
		if name, _, _ := strings.Cut(pair, "="); !hasKey(values, name) {
			env = append(env, pair)
		}
	}
	for name, value := range values {
		env = append(env, name+"="+value)
	}
	return env, nil
}

// Exec starts argv with the sealed secrets in dir as variables. It returns only when it cannot start argv.
func Exec(dir string, argv []string) error {
	if len(argv) == 0 {
		return errors.New("no command to start")
	}
	env, err := SecretsEnv(dir, os.Environ())
	if err != nil {
		return err
	}
	path := argv[0]
	if !strings.Contains(path, "/") {
		for _, pair := range env {
			if after, ok := strings.CutPrefix(pair, "PATH="); ok {
				_ = os.Setenv("PATH", after)
			}
		}
		if path, err = exec.LookPath(argv[0]); err != nil {
			return err
		}
	}
	return syscall.Exec(path, argv, env)
}

func hasKey(values map[string]string, key string) bool {
	_, ok := values[key]
	return ok
}
