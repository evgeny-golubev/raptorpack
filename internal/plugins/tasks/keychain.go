package tasks

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// security keeps the Google secrets in the Keychain. Tests point it at a stub.
var security = realSecurity

const realSecurity = "/usr/bin/security"

// The Keychain entries of 1.x, so its sign-in still works.
const (
	keychainService      = "google-tasks-client"
	keychainClient       = "client"        // the OAuth client's JSON file
	keychainRefreshToken = "refresh_token" // the sign-in
)

const keychainLimit = 30 * time.Second

// keychainRead gives the secret of an account, or "" when there is none or
// the Keychain can't be read.
func keychainRead(ctx context.Context, account string) string {
	if keychainGuard() != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, keychainLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, security, "find-generic-password", "-s", keychainService, "-a", account, "-w")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimRight(string(out), " \t\r\n")
}

// keychainWrite stores a secret through security's interactive mode, which
// reads the command from standard input, so the secret stays out of the
// process list. Its errors never hold the secret.
func keychainWrite(ctx context.Context, account, value string) error {
	if err := keychainGuard(); err != nil {
		return err
	}
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value)
	line := fmt.Sprintf("add-generic-password -U -s %s -a %s -w \"%s\"\n", keychainService, account, escaped)
	// A line break would end the command and run the rest as another one,
	// and security -i reads lines of about 4 KB at most.
	if strings.ContainsAny(value, "\r\n") || len(line) > 4000 {
		return errors.New("keychain: the value has a line break or is too long")
	}
	ctx, cancel := context.WithTimeout(ctx, keychainLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, security, "-i")
	cmd.Stdin = strings.NewReader(line)
	cmd.WaitDelay = time.Second
	// The output is left out of the error: security may repeat the command.
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("keychain: storing the %s failed: %w", account, err)
	}
	return nil
}

func keychainGuard() error {
	if security == realSecurity {
		return realInTest("the Keychain")
	}
	return nil
}
