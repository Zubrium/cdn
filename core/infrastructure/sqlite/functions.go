package sqlite

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"strings"
	"time"

	modernsqlite "modernc.org/sqlite"
)

func init() {
	modernsqlite.MustRegisterScalarFunction("core_now", 0, func(_ *modernsqlite.FunctionContext, _ []driver.Value) (driver.Value, error) {
		return formatSQLiteTime(time.Now()), nil
	})
	modernsqlite.MustRegisterScalarFunction("core_add_duration", 3, addSQLiteDuration)
	modernsqlite.MustRegisterScalarFunction("core_jsonb_contains", 2, sqliteJSONContains)
}

func addSQLiteDuration(_ *modernsqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
	if len(args) != 3 {
		return nil, errors.New("core_add_duration requires three arguments")
	}
	base, ok := args[0].(string)
	if !ok {
		return nil, errors.New("core_add_duration timestamp is invalid")
	}
	amount, err := numericInt64(args[1])
	if err != nil {
		return nil, err
	}
	unit, ok := args[2].(string)
	if !ok {
		return nil, errors.New("core_add_duration unit is invalid")
	}
	var delta time.Duration
	switch unit {
	case "microseconds":
		delta = time.Duration(amount) * time.Microsecond
	case "nanoseconds":
		delta = time.Duration(amount)
	default:
		return nil, fmt.Errorf("unsupported Core timestamp unit %q", unit)
	}
	parsed, err := time.Parse(time.RFC3339Nano, base)
	if err != nil {
		return nil, err
	}
	return formatSQLiteTime(parsed.Add(delta)), nil
}

func numericInt64(value driver.Value) (int64, error) {
	switch typed := value.(type) {
	case int64:
		return typed, nil
	case int32:
		return int64(typed), nil
	case float64:
		return int64(typed), nil
	case []byte:
		var parsed int64
		_, err := fmt.Sscan(string(typed), &parsed)
		return parsed, err
	case string:
		var parsed int64
		_, err := fmt.Sscan(typed, &parsed)
		return parsed, err
	default:
		return 0, fmt.Errorf("unsupported duration value %T", value)
	}
}

func sqliteJSONContains(_ *modernsqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
	if len(args) != 2 {
		return nil, errors.New("core_jsonb_contains requires two arguments")
	}
	container, err := decodeJSONNumberPreserving(sqliteText(args[0]))
	if err != nil {
		return nil, err
	}
	candidate, err := decodeJSONNumberPreserving(sqliteText(args[1]))
	if err != nil {
		return nil, err
	}
	return int64(boolAsInt(jsonContains(container, candidate))), nil
}

func decodeJSONNumberPreserving(value string) (any, error) {
	decoder := json.NewDecoder(bytes.NewBufferString(value))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("JSON value contains trailing data")
		}
		return nil, err
	}
	return decoded, nil
}

func sqliteText(value driver.Value) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []byte:
		return string(typed)
	default:
		return ""
	}
}

func boolAsInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func jsonContains(container, candidate any) bool {
	switch wanted := candidate.(type) {
	case map[string]any:
		actual, ok := container.(map[string]any)
		if !ok {
			return false
		}
		for key, value := range wanted {
			other, exists := actual[key]
			if !exists || !jsonContains(other, value) {
				return false
			}
		}
		return true
	case []any:
		actual, ok := container.([]any)
		if !ok {
			return false
		}
		for _, value := range wanted {
			found := false
			for _, other := range actual {
				if jsonContains(other, value) {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
		return true
	case json.Number:
		actual, ok := container.(json.Number)
		if !ok {
			return false
		}
		left, leftOK := new(big.Rat).SetString(string(actual))
		right, rightOK := new(big.Rat).SetString(string(wanted))
		return leftOK && rightOK && left.Cmp(right) == 0
	case string, bool, nil:
		return fmt.Sprintf("%#v", container) == fmt.Sprintf("%#v", candidate)
	default:
		return strings.TrimSpace(fmt.Sprint(container)) == strings.TrimSpace(fmt.Sprint(candidate))
	}
}
