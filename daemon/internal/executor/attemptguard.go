package executor

// canTerminateRecordedAttempt reports whether the recorded PID still belongs
// to the process this attempt started.
//
// A process matches only when both PID and start token agree. Entries without
// a token return false: leaving an orphan (reported as an unknown result) is
// safer than killing a process group that reused the PID.
func canTerminateRecordedAttempt(record AttemptRecord) bool {
	if record.PID <= 0 || record.PIDToken == "" {
		return false
	}
	token, ok := processStartToken(record.PID)
	if !ok {
		return false
	}
	return token == record.PIDToken
}
