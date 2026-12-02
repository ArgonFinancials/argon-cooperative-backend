package api

// THE BACKUP GATE, FOR FOUNDING IN THE APP (2026-11-06, 2026-12-02;
// LEDGER_CONTRACT §12, "Reachable is not ready").
//
// No society is founded while its backups would stay on this instance, or
// while the newest passing restore drill is more than 8 days old: the rule of
// 46-create-society.sh, the same 8 days, fixed here (DRILL_MAX_AGE_D tunes an
// alert and must never loosen this). The API cannot see the store, and the
// database could only know through a row someone writes; so the host writes
// a file (write_backup_gate, deploy/lib.sh, from 65-check-freshness.sh, as
// root) that the API container mounts read-only. The file says what it found;
// this decides. A file that has not been rewritten for 26 hours means the
// check stopped running, and is a closed gate, never an old "yes".

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	gateDrillMaxAge = 8 * 24 * time.Hour
	gateFileMaxAge  = 26 * time.Hour
)

// DefaultGateFile: where the compose file mounts the host's gate (read-only).
const DefaultGateFile = "/run/argon-gate/backup-gate"

// gateClosed: why founding is refused now, in words for a super admin; ""
// when the gate is open.
func gateClosed(path string, now time.Time) string {
	if path == "" {
		return "this server has no backup gate configured, so no society can be founded here"
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Sprintf("the backup check's record (%s) cannot be read: 65-check-freshness.sh writes it on the server", path)
	}
	v := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		if k, val, ok := strings.Cut(sc.Text(), "="); ok {
			v[k] = val
		}
	}
	written, err := strconv.ParseInt(v["written_at"], 10, 64)
	if err != nil {
		return "the backup check's record says no time it was written: run 65-check-freshness.sh on the server"
	}
	if age := now.Sub(time.Unix(written, 0)); age > gateFileMaxAge || age < -time.Hour {
		return fmt.Sprintf("the backup check last ran %s ago (more than 26 hours): it has stopped running, so the backups are not known to be safe", age.Round(time.Hour))
	}
	if !strings.HasPrefix(v["store"], "s3://") {
		return fmt.Sprintf("the backups go to %q, not s3://: no society is founded while its backups would stay on this instance", v["store"])
	}
	drill, err := strconv.ParseInt(v["drill_at"], 10, 64)
	if v["drill"] == "" || err != nil {
		return "no passing restore drill is recorded: run 60-restore.sh --drill, and found the society once it passes"
	}
	if age := now.Sub(time.Unix(drill, 0)); age > gateDrillMaxAge {
		return fmt.Sprintf("the newest passing restore drill is %d days old (at most 8): run 60-restore.sh --drill, and found the society once it passes", int(age.Hours()/24))
	}
	return ""
}
