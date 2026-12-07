package githook

import "goodkind.io/.dotfiles/internal/agentenv"

func checkoutHarnessActive() bool {
	return agentenv.ActiveExcept(agentenv.Zed)
}

// harnessActive reports whether the current process is a non-Cursor agent CLI.
// Names match home/.zshenv except CURSOR_AGENT, which is omitted so Cursor may
// do git work on the primary checkout. DOTFILES_AGENT_SHELL is ignored because
// Cursor sets it. There is no override environment variable.
func harnessActive() bool {
	return agentenv.ActiveExcept(agentenv.Cursor, agentenv.Zed)
}
