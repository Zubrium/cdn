package sqlite

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	jsonCastPattern        = regexp.MustCompile(`\$(\d+)\s*::\s*jsonb\b`)
	anyArrayPattern        = regexp.MustCompile(`(?i)([a-z_][a-z0-9_.]*)\s*=\s*ANY\(\$(\d+)::(?:uuid|text)\[\]\)`)
	allArrayPattern        = regexp.MustCompile(`(?i)([a-z_][a-z0-9_.]*)\s*(?:<>|!=)\s*ALL\(\$(\d+)::text\[\]\)`)
	castPattern            = regexp.MustCompile(`(?i)::\s*(?:double\s+precision|timestamptz|uuid|text|jsonb|bigint|integer|smallint|boolean|text\[\]|uuid\[\])`)
	lockPattern            = regexp.MustCompile(`(?is)\s+FOR\s+(?:UPDATE|SHARE)(?:\s+OF\s+[a-z0-9_,.]+)?(?:\s+SKIP\s+LOCKED)?`)
	clockAddPattern        = regexp.MustCompile(`(?i)clock_timestamp\(\)\s*\+\s*\(\s*\$(\d+)::bigint\s*\*\s*interval\s*'1\s+microsecond'\s*\)`)
	nowAddPattern          = regexp.MustCompile(`(?i)now\(\)\s*\+\s*make_interval\(\s*secs\s*=>\s*\$(\d+)::double\s+precision\s*/\s*1000000000\.0\s*\)`)
	jsonContainmentPattern = regexp.MustCompile(`(?i)([a-z_][a-z0-9_.]*)\s*@>\s*(\$\d+)(?:::\s*jsonb)?`)
	strposPattern          = regexp.MustCompile(`(?i)strpos\(\s*lower\(([^()]*)\)\s*,\s*lower\(([^()]*)\)\s*\)`)
	schemaPattern          = regexp.MustCompile(`\b(access|files|uploads|file_index|engine_data|coordination)\.`)
)

type expandedArray struct{ values []any }

func rewriteSQL(query string, args []any) (string, []any, error) {
	if strings.TrimSpace(query) == "" {
		return "", nil, errors.New("empty SQLite query")
	}
	query = clockAddPattern.ReplaceAllStringFunc(query, func(match string) string {
		return "core_add_duration(core_now(),$" + clockAddPattern.FindStringSubmatch(match)[1] + ",'microseconds')"
	})
	query = nowAddPattern.ReplaceAllStringFunc(query, func(match string) string {
		return "core_add_duration(core_now(),$" + nowAddPattern.FindStringSubmatch(match)[1] + ",'nanoseconds')"
	})
	query, literals := protectSQLLiterals(query)
	jsonArgs := make(map[int]struct{})
	for _, match := range jsonCastPattern.FindAllStringSubmatch(query, -1) {
		index, err := strconv.Atoi(match[1])
		if err != nil {
			return "", nil, errors.New("invalid PostgreSQL parameter index")
		}
		jsonArgs[index] = struct{}{}
	}
	query = jsonContainmentPattern.ReplaceAllString(query, "core_jsonb_contains($1,$2)")
	query = anyArrayPattern.ReplaceAllStringFunc(query, func(match string) string {
		parts := anyArrayPattern.FindStringSubmatch(match)
		return parts[1] + " IN (__SQLARRAY_" + parts[2] + "__)"
	})
	query = allArrayPattern.ReplaceAllStringFunc(query, func(match string) string {
		parts := allArrayPattern.FindStringSubmatch(match)
		return parts[1] + " NOT IN (__SQLARRAY_" + parts[2] + "__)"
	})
	query = regexp.MustCompile(`(?i)\barray_agg\s*\(`).ReplaceAllString(query, "json_group_array(")
	query = regexp.MustCompile(`(?i)ARRAY\s*\[\s*\]\s*::\s*text\[\]`).ReplaceAllString(query, "'[]'")
	query = regexp.MustCompile(`(?i)unnest\(s\.group_keys\)\s+AS\s+target\(group_key\)`).ReplaceAllString(query, "json_each(s.group_keys) AS target")
	query = regexp.MustCompile(`(?i)target\.group_key\b`).ReplaceAllString(query, "target.value")
	query = strposPattern.ReplaceAllString(query, "instr(lower(CAST($1 AS TEXT)),lower($2))")
	query = regexp.MustCompile(`(?i)\bLEAST\s*\(`).ReplaceAllString(query, "MIN(")
	query = regexp.MustCompile(`(?i)\bGREATEST\s*\(`).ReplaceAllString(query, "MAX(")
	query = regexp.MustCompile(`(?i)\bUPDATE\s+([a-z_][a-z0-9_.]*)\s+([a-z_][a-z0-9_]*)\s+SET\b`).ReplaceAllString(query, "UPDATE $1 AS $2 SET")
	query = regexp.MustCompile(`(?i)\bclock_timestamp\(\)|\bnow\(\)`).ReplaceAllString(query, "core_now()")
	query = regexp.MustCompile(`(?i)SELECT\s+pg_notify\([^;]*\)`).ReplaceAllString(query, "SELECT 1")
	query = regexp.MustCompile(`(?is)SELECT\s+pg_advisory_xact_lock\([^;]*\)`).ReplaceAllString(query, "SELECT 1")
	query = regexp.MustCompile(`(?is)SELECT\s+pg_advisory_(?:try_)?lock\([^;]*\)`).ReplaceAllString(query, "SELECT 1")
	query = regexp.MustCompile(`(?is)SELECT\s+pg_advisory_unlock\([^;]*\)`).ReplaceAllString(query, "SELECT 1")
	query = schemaPattern.ReplaceAllString(query, "${1}_")
	query = castPattern.ReplaceAllString(query, "")
	query = lockPattern.ReplaceAllString(query, "")
	query = restoreSQLLiterals(query, literals)

	arrayValues := make(map[int]expandedArray)
	for index := 1; index <= len(args); index++ {
		marker := fmt.Sprintf("__SQLARRAY_%d__", index)
		if !strings.Contains(query, marker) {
			continue
		}
		values, err := arrayArgument(args[index-1])
		if err != nil {
			return "", nil, fmt.Errorf("SQLite array parameter %d: %w", index, err)
		}
		arrayValues[index] = expandedArray{values: values}
	}

	var output strings.Builder
	output.Grow(len(query) + len(args)*2)
	bound := make([]any, 0, len(args))
	for i := 0; i < len(query); {
		if query[i] == '\'' {
			output.WriteByte(query[i])
			i++
			for i < len(query) {
				output.WriteByte(query[i])
				if query[i] == '\'' {
					if i+1 < len(query) && query[i+1] == '\'' {
						output.WriteByte(query[i+1])
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			continue
		}
		if query[i] == '"' || query[i] == '`' {
			quote := query[i]
			output.WriteByte(quote)
			i++
			for i < len(query) {
				output.WriteByte(query[i])
				if query[i] == quote {
					if i+1 < len(query) && query[i+1] == quote {
						output.WriteByte(query[i+1])
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			continue
		}
		if strings.HasPrefix(query[i:], "__SQLARRAY_") {
			markerStart := i + len("__SQLARRAY_")
			end := strings.Index(query[markerStart:], "__")
			if end < 0 {
				return "", nil, errors.New("invalid SQLite array expansion marker")
			}
			markerEnd := markerStart + end + 2
			marker := query[markerStart : markerEnd-2]
			index, err := strconv.Atoi(marker)
			if err != nil {
				return "", nil, errors.New("invalid SQLite array expansion index")
			}
			array, ok := arrayValues[index]
			if !ok {
				return "", nil, fmt.Errorf("SQLite array parameter %d is missing", index)
			}
			if len(array.values) == 0 {
				output.WriteString("SELECT NULL WHERE 0")
			} else {
				for valueIndex, value := range array.values {
					if valueIndex > 0 {
						output.WriteByte(',')
					}
					output.WriteByte('?')
					bound = append(bound, normalizeArgument(value, false))
				}
			}
			i = markerEnd
			continue
		}
		if query[i] == '$' && i+1 < len(query) && query[i+1] >= '0' && query[i+1] <= '9' {
			j := i + 1
			for j < len(query) && query[j] >= '0' && query[j] <= '9' {
				j++
			}
			index, err := strconv.Atoi(query[i+1 : j])
			if err != nil || index < 1 || index > len(args) {
				return "", nil, fmt.Errorf("SQLite query references invalid PostgreSQL parameter %q", query[i:j])
			}
			if _, expanded := arrayValues[index]; expanded {
				return "", nil, fmt.Errorf("SQLite array parameter %d is used outside an array operator", index)
			}
			output.WriteByte('?')
			_, isJSON := jsonArgs[index]
			bound = append(bound, normalizeArgument(args[index-1], isJSON))
			i = j
			continue
		}
		output.WriteByte(query[i])
		i++
	}
	return strings.TrimSpace(output.String()), bound, nil
}

func protectSQLLiterals(query string) (string, []string) {
	var output strings.Builder
	literals := make([]string, 0)
	for i := 0; i < len(query); {
		quote := query[i]
		if quote != '\'' && quote != '"' && quote != '`' {
			output.WriteByte(query[i])
			i++
			continue
		}
		start := i
		i++
		for i < len(query) {
			if query[i] == quote {
				if i+1 < len(query) && query[i+1] == quote {
					i += 2
					continue
				}
				i++
				break
			}
			i++
		}
		literals = append(literals, query[start:i])
		fmt.Fprintf(&output, "__SQLLITERAL_%d__", len(literals)-1)
	}
	return output.String(), literals
}

func restoreSQLLiterals(query string, literals []string) string {
	for i, literal := range literals {
		query = strings.ReplaceAll(query, fmt.Sprintf("__SQLLITERAL_%d__", i), literal)
	}
	return query
}

func arrayArgument(value any) ([]any, error) {
	switch values := value.(type) {
	case []string:
		result := make([]any, len(values))
		for i := range values {
			result[i] = values[i]
		}
		return result, nil
	case []uuid.UUID:
		result := make([]any, len(values))
		for i := range values {
			result[i] = values[i].String()
		}
		return result, nil
	case []any:
		return values, nil
	default:
		return nil, fmt.Errorf("unsupported array type %T", value)
	}
}

func normalizeArgument(value any, jsonValue bool) any {
	switch typed := value.(type) {
	case uuid.UUID:
		return typed.String()
	case *uuid.UUID:
		if typed == nil {
			return nil
		}
		return typed.String()
	case time.Time:
		return formatSQLiteTime(typed)
	case *time.Time:
		if typed == nil {
			return nil
		}
		return formatSQLiteTime(*typed)
	case json.RawMessage:
		return string(typed)
	case []byte:
		if jsonValue {
			return string(typed)
		}
		return typed
	case []string:
		encoded, _ := json.Marshal(typed)
		return string(encoded)
	default:
		return value
	}
}

func formatSQLiteTime(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000000000Z")
}
