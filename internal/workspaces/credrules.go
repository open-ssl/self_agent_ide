package workspaces

import "strings"

// CredentialsRule: tells the agent that logins, passwords and tokens are already in its process
// environment (the workspace's Keychain secrets), by name only: values never enter the prompt.
func CredentialsRule(secrets []string) string {
	if len(secrets) == 0 {
		return ""
	}
	return "Credentials: logins, passwords and tokens for the project's services and stands are already in your process environment, under these variable names: " +
		strings.Join(secrets, ", ") + ". Take them from there yourself (read the variable in the shell, or in a form-login tool by name); never ask the user for them, never print or log their values, never write them into files or the chat."
}
