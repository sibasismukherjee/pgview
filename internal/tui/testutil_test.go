package tui

import "testing"

// setTestHome points os.UserHomeDir at dir on every development platform:
// Unix reads $HOME, Windows (including Go run from Cygwin or Git Bash) reads
// %USERPROFILE%. Without both, tests on Windows would touch the real home.
func setTestHome(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
}
