package stage

import (
	"fmt"
	"os/exec"
	"strings"
)

// DetectGhToken retrieves the GitHub token from the gh CLI.
func DetectGhToken() (string, error) {
	out, err := exec.Command("gh", "auth", "token").Output()
	if err != nil {
		return "", fmt.Errorf("failed to get token from 'gh auth token': %w (is gh CLI installed and authenticated?)", err)
	}
	token := strings.TrimSpace(string(out))
	if token == "" {
		return "", fmt.Errorf("'gh auth token' returned empty token")
	}
	return token, nil
}
