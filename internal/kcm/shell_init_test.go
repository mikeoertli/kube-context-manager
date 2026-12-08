package kcm

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestShellInitDefaultLocal(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh unavailable")
	}
	for _, tc := range []struct {
		name                           string
		files                          map[string][]string
		settings                       string
		wantContext, wantFile          string
		badSettings, badConfig, remote bool
		waive                          bool
		wantWarning                    bool
	}{
		{name: "only context", files: map[string][]string{"lab.yaml": {"local-lab"}}, wantContext: "local-lab", wantFile: "lab.yaml"},
		{name: "prefer config file", files: map[string][]string{"config": {"beta", "zeta"}, "other.yaml": {"aaa", "config"}}, wantContext: "beta", wantFile: "config"},
		{name: "stable first context", files: map[string][]string{"a.yaml": {"beta"}, "z.yaml": {"alpha"}}, wantContext: "alpha", wantFile: "z.yaml"},
		{name: "expiry opt out does not disable startup", files: map[string][]string{"config": {"local-lab"}}, settings: "auto_revert_local = false\n", wantContext: "local-lab", wantFile: "config"},
		{name: "configured local timeout", files: map[string][]string{"config": {"local-lab"}}, settings: "[profiles.local]\ntimeout='1h'\n", wantContext: "local-lab", wantFile: "config"},
		{name: "no configs"},
		{name: "malformed settings", badSettings: true, wantWarning: true},
		{name: "malformed config", badConfig: true, wantWarning: true},
		{name: "waived remote is not default", remote: true, waive: true},
		{name: "unwaived remote is not default", remote: true, wantWarning: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t)
			for file, names := range tc.files {
				writeConfig(t, filepath.Join(s.Root, file), "https://localhost:6443", names...)
			}
			if tc.settings != "" {
				content, _ := os.ReadFile(s.Path)
				if err := os.WriteFile(s.Path, append(content, []byte(tc.settings)...), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.badSettings {
				if err := os.WriteFile(s.Path, []byte("invalid = [\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.badConfig {
				if err := atomicWrite(filepath.Join(s.Root, "config"), []byte("contexts: [invalid"), false); err != nil {
					t.Fatal(err)
				}
			}
			if tc.remote {
				writeConfig(t, filepath.Join(s.Root, "config"), "https://remote.invalid", "remote")
				if tc.waive {
					if _, err := run(t, "waive", "remote"); err != nil {
						t.Fatal(err)
					}
				}
			}
			var code bytes.Buffer
			if err := shellInit(&code, "zsh", s.Path); err != nil {
				t.Fatal(err)
			}
			// Do not run the Go test binary as the doctor command inside generated init.
			script := strings.ReplaceAll(code.String(), `"$_KCM_BIN" doctor --quiet`, ":")
			script += "\nprintf '%s|%s|%s|%s|%s|%s|%s|%s|%s' \"$KCM_PROFILE\" \"${KCM_CONTEXT:-}\" \"$KUBECONFIG\" \"${KCM_EXPIRES_AT:-}\" \"${KCM_PREVIOUS_CONTEXT:-}\" \"${KCM_HISTORY:-}\" \"${KCM_PROMPT_ACTIVE_VAR:-}\" \"${KCM_PROMPT_TEXT_local:-}\" \"${KCM_PROMPT_TEXT_prod:-}\""
			cmd := exec.Command(zsh, "-f", "-c", script)
			cmd.Env = append(filteredEnv("KCM_PROFILE", "KCM_CONTEXT", "KCM_FILE", "KUBECONFIG", "KCM_EXPIRES_AT", "KCM_PREVIOUS_CONTEXT", "KCM_PREVIOUS_FILE", "KCM_PREVIOUS_PROFILE", "KCM_HISTORY", "KCM_PROMPT_ENABLED", "KCM_PROMPT_ACTIVE_VAR", "KCM_PROMPT_TEXT_prod"), "KCM_PROFILE=prod", "KCM_CONTEXT=remote", "KCM_FILE=/old-prod", "KUBECONFIG=/old-prod", "KCM_EXPIRES_AT=9999999999", "KCM_PREVIOUS_CONTEXT=old", "KCM_PREVIOUS_FILE=/older", "KCM_PREVIOUS_PROFILE=prod", "KCM_HISTORY=old-history", "KCM_PROMPT_ENABLED=1", "KCM_PROMPT_ACTIVE_VAR=KCM_PROMPT_TEXT_prod", "KCM_PROMPT_TEXT_prod=prod · remote")
			var messages bytes.Buffer
			cmd.Stderr = &messages
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("startup: %v %s", err, messages.String())
			}
			fields := strings.Split(string(out), "|")
			file := "/dev/null"
			name := tc.wantContext
			promptName := name
			if tc.wantFile != "" {
				file = filepath.Join(s.Root, tc.wantFile)
			}
			if promptName == "" {
				promptName = "—"
			}
			if len(fields) != 9 || fields[0] != "local" || fields[1] != name || fields[2] != file || fields[4] != "" || fields[5] != "" || fields[6] != "KCM_PROMPT_TEXT_local" || fields[8] != "" || !strings.HasPrefix(fields[7], "🏠 local · "+promptName) {
				t.Fatalf("startup state: %s", out)
			}
			if strings.Contains(tc.settings, "1h") {
				deadline, err := strconv.ParseInt(fields[3], 10, 64)
				if err != nil || deadline < time.Now().Add(59*time.Minute).Unix() || deadline > time.Now().Add(61*time.Minute).Unix() {
					t.Fatalf("local deadline: %s", fields[3])
				}
			} else if fields[3] != "" {
				t.Fatalf("inherited deadline: %s", fields[3])
			}
			if strings.Contains(messages.String(), "could not select the default local context") != tc.wantWarning {
				t.Fatalf("unexpected diagnostics: %s", messages.String())
			}
		})
	}
}

func TestShellInitLocalSymlink(t *testing.T) {
	s := fixture(t)
	source := filepath.Join(t.TempDir(), "source.yaml")
	writeConfig(t, source, "https://localhost:6443", "local")
	if err := os.MkdirAll(s.Root, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(s.Root, "config")
	if err := os.Symlink(source, link); err != nil {
		t.Fatal(err)
	}
	original, _ := os.ReadFile(source)
	for _, shell := range []string{"zsh", "bash"} {
		var code bytes.Buffer
		if err := shellInit(&code, shell, s.Path); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(code.String(), "export KUBECONFIG="+quote(link)) || !strings.Contains(code.String(), "export KCM_FILE="+quote(link)) {
			t.Fatalf("lost symlink path in %s init", shell)
		}
	}
	after, _ := os.ReadFile(source)
	if !bytes.Equal(original, after) {
		t.Fatal("startup rewrote source config")
	}
}
