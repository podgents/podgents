// Package migrations embeds versioned SQL migrations. File naming: <version>_<name>.up.sql / .down.sql.
//
// Rules:
//   - Version numbers increase monotonically; released migrations must not be edited; a checksum mismatch refuses startup to prevent schema drift across environments.
//   - Each migration runs in a single transaction; failure rolls back entirely, leaving no partial schema.
//   - Every migration must provide a down script; destructive downs must document their impact in the script.
//   - 0001 is the consolidated baseline; every later migration extends it instead of creating a new starting point.
package migrations

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

//go:embed sql/*.sql
var files embed.FS

// ConsolidatedThrough is the last version of the chain that was squashed into the baseline.
// A database that recorded versions 1..ConsolidatedThrough already carries the baseline schema.
const ConsolidatedThrough int64 = 98

// Migration is a versioned migration.
type Migration struct {
	Version  int64
	Name     string
	UpSQL    string
	DownSQL  string
	Checksum string
}

// Load parses the embedded migrations and returns them in ascending version order.
func Load() ([]Migration, error) {
	entries, err := files.ReadDir("sql")
	if err != nil {
		return nil, err
	}
	byVersion := map[int64]*Migration{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		parts := strings.SplitN(entry.Name(), "_", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("migration %q: expected <version>_<name>.<up|down>.sql", entry.Name())
		}
		version, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("migration %q: %w", entry.Name(), err)
		}
		rest := parts[1]
		direction := ""
		switch {
		case strings.HasSuffix(rest, ".up.sql"):
			direction = "up"
			rest = strings.TrimSuffix(rest, ".up.sql")
		case strings.HasSuffix(rest, ".down.sql"):
			direction = "down"
			rest = strings.TrimSuffix(rest, ".down.sql")
		default:
			return nil, fmt.Errorf("migration %q: expected .up.sql or .down.sql", entry.Name())
		}
		data, err := files.ReadFile("sql/" + entry.Name())
		if err != nil {
			return nil, err
		}
		migration, ok := byVersion[version]
		if !ok {
			migration = &Migration{Version: version, Name: rest}
			byVersion[version] = migration
		}
		if migration.Name != rest {
			return nil, fmt.Errorf("migration %d: name mismatch %q vs %q", version, migration.Name, rest)
		}
		switch direction {
		case "up":
			migration.UpSQL = string(data)
		case "down":
			migration.DownSQL = string(data)
		}
	}

	out := make([]Migration, 0, len(byVersion))
	for _, migration := range byVersion {
		if strings.TrimSpace(migration.UpSQL) == "" {
			return nil, fmt.Errorf("migration %d: missing up script", migration.Version)
		}
		if strings.TrimSpace(migration.DownSQL) == "" {
			return nil, fmt.Errorf("migration %d: missing down script (every migration must be reversible)", migration.Version)
		}
		sum := sha256.Sum256([]byte(migration.UpSQL + "\n--\n" + migration.DownSQL))
		migration.Checksum = hex.EncodeToString(sum[:])
		out = append(out, *migration)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	for i := 1; i < len(out); i++ {
		if out[i].Version == out[i-1].Version {
			return nil, fmt.Errorf("duplicate migration version %d", out[i].Version)
		}
	}
	return out, nil
}
