package core

import "testing"

func TestGitCommandRejectsUnknownSubcmdAndForbiddenFlags(t *testing.T) {
	if cmd, err := gitCommand(gitSubcmd("checkout"), ".", "HEAD"); err == nil || cmd != nil {
		t.Fatalf("expected error and nil cmd for unknown subcommand, got cmd=%v err=%v", cmd, err)
	}
	for _, flag := range []string{"--textconv", "--filters", "--ext-diff", "--textconv=foo"} {
		if cmd, err := gitCommand(gitCatFile, ".", flag); err == nil || cmd != nil {
			t.Fatalf("expected error and nil cmd for forbidden flag %q, got cmd=%v err=%v", flag, cmd, err)
		}
	}
	// A path argument after "--" is allowed even if it matches a flag name.
	if cmd, err := gitCommand(gitLsFiles, ".", "--", "--textconv"); err != nil || cmd == nil {
		t.Fatalf("expected path after -- to be allowed, got cmd=%v err=%v", cmd, err)
	}
}
