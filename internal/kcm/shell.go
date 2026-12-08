package kcm

import (
	_ "embed"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"
)

//go:embed shell/common.sh
var commonShell string

//go:embed shell/zsh.sh
var zshShell string

//go:embed shell/bash.sh
var bashShell string

func shellInit(w io.Writer, shell, settings string) error {
	if shell != "zsh" && shell != "bash" {
		return fmt.Errorf("supported shells: zsh, bash (4.4+)")
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	s, localErr := loadSettings(settings)
	var selected *Context
	if localErr == nil {
		settings = s.Path
		selected, localErr = s.defaultLocalContext()
	}
	fmt.Fprintln(w, "# kcm shell integration; source after other shell/keybinding plugins.")
	// Always discard inherited remote selection, deadline, and history, even
	// when settings or discovery fail. The caller can safely eval this output.
	reset(w, "local")
	emit(w, "KCM_SETTINGS", settings)
	if selected != nil {
		emit(w, "KCM_CONTEXT", selected.Name)
		emit(w, "KCM_FILE", selected.File)
		emit(w, "KUBECONFIG", selected.File)
		if timeout := s.timeout("local", selected.File); timeout > 0 {
			emit(w, "KCM_EXPIRES_AT", strconv.FormatInt(time.Now().Add(timeout).Unix(), 10))
		}
	}
	fmt.Fprintf(w, "_KCM_BIN=%s\n", quote(bin))
	commands := " help __complete __completeNoDesc "
	for _, cmd := range newCommand("", false).Commands() {
		commands += cmd.Name() + " "
		for _, alias := range cmd.Aliases {
			commands += alias + " "
		}
	}
	fmt.Fprintf(w, "_KCM_COMMANDS=%s\n", quote(commands))
	if s != nil {
		s.emitPromptMetadata(w, "local")
	} else {
		fmt.Fprintln(w, "_KCM_PROFILE_EMOJI='🏠'\n_KCM_LOCAL_EMOJI='🏠'")
	}
	if localErr != nil {
		fmt.Fprintf(w, "printf '%%s\\n' %s >&2\n", quote("kcm: could not select the default local context: "+localErr.Error()))
	}
	fmt.Fprintln(w, commonShell)
	if shell == "zsh" {
		fmt.Fprintln(w, zshShell)
	} else {
		fmt.Fprintln(w, bashShell)
	}
	return nil
}

// Refresh symbols during explicit KCM actions, never while rendering a prompt.
func (s *Settings) emitPromptMetadata(w io.Writer, profile string) {
	fmt.Fprintf(w, "_KCM_PROFILE_EMOJI=%s\n_KCM_LOCAL_EMOJI=%s\n",
		quote(s.Profiles[profile].Emoji), quote(s.Profiles["local"].Emoji))
}
