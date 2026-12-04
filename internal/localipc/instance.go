// Package localipc connects a CLI to the local Lever instance for a data directory.
package localipc

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

const (
	// OperatorHeader carries the per-instance secret proving local operator access to dataDir.
	OperatorHeader    = "X-Lever-Operator"
	operatorTokenFile = "cli-operator.token"
)

func operatorTokenPath(dataDir string) string {
	return filepath.Join(dataDir, operatorTokenFile)
}

func WriteOperatorToken(dataDir, token string) error {
	path := operatorTokenPath(dataDir)
	tmp, err := os.CreateTemp(dataDir, ".cli-operator-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if _, err := tmp.WriteString(token); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func ReadOperatorToken(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		return ""
	}
	raw, err := os.ReadFile(operatorTokenPath(dataDir))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func RemoveOperatorToken(dataDir string) {
	if strings.TrimSpace(dataDir) == "" {
		return
	}
	_ = os.Remove(operatorTokenPath(dataDir))
}

func instanceID(dataDir string) (string, error) {
	dir, err := filepath.Abs(dataDir)
	if err != nil {
		return "", err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(dir))
	return hex.EncodeToString(sum[:16]), nil
}
