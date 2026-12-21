package app

import (
	"strings"

	"github.com/podgents/podgents/server/internal/connection"
)

func applyEnvOperations(envValues map[string]string, ops []EnvVarInput) error {
	for _, item := range ops {
		key := strings.TrimSpace(item.Key)
		if !envKeyPattern.MatchString(key) {
			return errInvalid("env.key", "invalid_key")
		}
		switch item.ValueOperation {
		case "keep":
			if _, ok := envValues[key]; !ok {
				return errInvalid("env", "keep_requires_existing")
			}
		case "set":
			if connection.IsMaskedSecret(item.Value) {
				return errInvalid("env.value", "masked_value")
			}
			if len(item.Value) > maxEnvValue {
				return errInvalid("env.value", "too_long")
			}
			envValues[key] = item.Value
		case "clear":
			delete(envValues, key)
		default:
			return errInvalid("env.value_operation", "must_be_keep_set_or_clear")
		}
	}
	return nil
}

func validateCommand(field string, values []string) ([]string, error) {
	if len(values) > maxCommandParts {
		return nil, errInvalid(field, "too_many_parts")
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if len(value) > maxCommandLength || strings.ContainsRune(value, '\x00') {
			return nil, errInvalid(field, "invalid_value")
		}
		out = append(out, value)
	}
	return out, nil
}

func validateResources(in Resources) error {
	nonNegative := func(field string, value *int64, max int64) error {
		if value != nil && (*value < 0 || *value > max) {
			return errInvalid(field, "out_of_range")
		}
		return nil
	}
	if err := nonNegative("resources.cpu_request_millicores", in.CPURequestMillicores, maxCPU); err != nil {
		return err
	}
	if err := nonNegative("resources.cpu_limit_millicores", in.CPULimitMillicores, maxCPU); err != nil {
		return err
	}
	if err := nonNegative("resources.memory_request_bytes", in.MemoryRequestBytes, maxMemoryBytes); err != nil {
		return err
	}
	if err := nonNegative("resources.memory_limit_bytes", in.MemoryLimitBytes, maxMemoryBytes); err != nil {
		return err
	}
	if in.CPURequestMillicores != nil && in.CPULimitMillicores != nil &&
		*in.CPURequestMillicores > *in.CPULimitMillicores {
		return errInvalid("resources", "request_exceeds_limit")
	}
	if in.MemoryRequestBytes != nil && in.MemoryLimitBytes != nil &&
		*in.MemoryRequestBytes > *in.MemoryLimitBytes {
		return errInvalid("resources", "request_exceeds_limit")
	}
	return nil
}

func validateHealthCheck(in HealthCheck) error {
	_, err := normalizeHealthCheck("health_check", in)
	return err
}

func normalizeHealthCheck(field string, in HealthCheck) (HealthCheck, error) {
	out := HealthCheck{
		Type:                strings.ToLower(strings.TrimSpace(in.Type)),
		Path:                strings.TrimSpace(in.Path),
		Port:                in.Port,
		InitialDelaySeconds: in.InitialDelaySeconds,
		PeriodSeconds:       in.PeriodSeconds,
		TimeoutSeconds:      in.TimeoutSeconds,
		FailureThreshold:    in.FailureThreshold,
	}
	if len(in.Command) > 0 {
		out.Command = append([]string{}, in.Command...)
	}
	for sub, value := range map[string]int{
		field + ".initial_delay_seconds": out.InitialDelaySeconds,
		field + ".period_seconds":        out.PeriodSeconds,
		field + ".timeout_seconds":       out.TimeoutSeconds,
		field + ".failure_threshold":     out.FailureThreshold,
	} {
		if value < 0 || value > 86400 {
			return HealthCheck{}, errInvalid(sub, "out_of_range")
		}
	}
	switch ResolveHealthCheckType(out) {
	case "":
		return HealthCheck{
			InitialDelaySeconds: out.InitialDelaySeconds,
			PeriodSeconds:       out.PeriodSeconds,
			TimeoutSeconds:      out.TimeoutSeconds,
			FailureThreshold:    out.FailureThreshold,
		}, nil
	case HealthCheckHTTP:
		if out.Path == "" || !strings.HasPrefix(out.Path, "/") || len(out.Path) > 1024 || strings.ContainsAny(out.Path, " \t\r\n\x00") {
			return HealthCheck{}, errInvalid(field+".path", "must_start_with_slash")
		}
		if out.Port < 0 || out.Port > 65535 {
			return HealthCheck{}, errInvalid(field+".port", "out_of_range")
		}
		if len(out.Command) > 0 {
			return HealthCheck{}, errInvalid(field+".command", "unexpected_for_http_probe")
		}
		out.Type, out.Command = HealthCheckHTTP, nil
		return out, nil
	case HealthCheckTCP:
		if out.Port < 0 || out.Port > 65535 {
			return HealthCheck{}, errInvalid(field+".port", "out_of_range")
		}
		if out.Path != "" {
			return HealthCheck{}, errInvalid(field+".path", "unexpected_for_tcp_probe")
		}
		if len(out.Command) > 0 {
			return HealthCheck{}, errInvalid(field+".command", "unexpected_for_tcp_probe")
		}
		out.Type, out.Path, out.Command = HealthCheckTCP, "", nil
		return out, nil
	case HealthCheckExec:
		cmd, err := validateCommand(field+".command", out.Command)
		if err != nil {
			return HealthCheck{}, err
		}
		if len(cmd) == 0 || strings.TrimSpace(cmd[0]) == "" {
			return HealthCheck{}, errInvalid(field+".command", "required")
		}
		if out.Path != "" {
			return HealthCheck{}, errInvalid(field+".path", "unexpected_for_exec_probe")
		}
		if out.Port != 0 {
			return HealthCheck{}, errInvalid(field+".port", "unexpected_for_exec_probe")
		}
		out.Type, out.Path, out.Port, out.Command = HealthCheckExec, "", 0, cmd
		return out, nil
	default:
		return HealthCheck{}, errInvalid(field+".type", "must_be_http_tcp_or_exec")
	}
}
