package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// hostIDFile stores this machine's stable identifier. It only merges multiple space
// registrations from the same physical machine into one update target (one upgrade per
// machine); it does no authentication and exposes no extra information across spaces.
const hostIDFile = "host-id"

// EnsureHostID reads or generates the host identifier.
//
// Generation: hex of 16 random bytes, written via temp file + rename with mode 0600.
// If it already exists it is returned unchanged and never overwritten: overwriting would
// make one machine appear as two update targets on the control side.
func EnsureHostID(dataDir string) (string, error) {
	if strings.TrimSpace(dataDir) == "" {
		return "", errors.New("host id: data dir is required")
	}
	path := filepath.Join(dataDir, hostIDFile)
	if data, err := os.ReadFile(path); err == nil {
		value := strings.TrimSpace(string(data))
		if len(value) >= 8 && len(value) <= 64 {
			return value, nil
		}
		return "", fmt.Errorf("host id file %s is malformed; move it aside to regenerate", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	value := hex.EncodeToString(buffer)
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", err
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, []byte(value), 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(temp, path); err != nil {
		_ = os.Remove(temp)
		return "", err
	}
	return value, nil
}
