package prerender

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"regexp"
	"strings"
	"unicode/utf8"

	prerendercontract "github.com/Zubrium/cdn/pkg/contracts/prerender"
)

var (
	ErrInvalidPlan        = errors.New("prerender_invalid_plan")
	ErrPlanDigestMismatch = errors.New("prerender_plan_digest_mismatch")
	ErrInvalidResult      = errors.New("prerender_invalid_result")
	digestPattern         = regexp.MustCompile(`^[a-f0-9]{64}$`)
	identifierPattern     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$`)
)

// invalidResultAt adds a fixed, internal pipeline stage to the stable public
// error class. Call sites pass only source-controlled stage names; never pass
// feature output, file paths, or request data here.
func invalidResultAt(stage string) error {
	return fmt.Errorf("%w: %s", ErrInvalidResult, stage)
}

// Limits are required operator configuration, never silently defaulted.
type Limits struct {
	MaxPlanBytes     int
	MaxArtifacts     int
	MaxArtifactBytes int64
	MaxTotalBytes    int64
}

func (limits Limits) Validate() error {
	if limits.MaxPlanBytes <= 0 || limits.MaxPlanBytes > 16<<20 || limits.MaxArtifacts <= 0 || limits.MaxArtifacts > 10000 ||
		limits.MaxArtifactBytes <= 0 || limits.MaxTotalBytes < limits.MaxArtifactBytes {
		return ErrInvalidPlan
	}
	return nil
}

// ValidatePlan verifies the bounded serialized plan envelope, rejects
// ambiguous duplicate keys, and checks that its trusted input recomputes the
// exact digest pinned by the Website build workflow.
func ValidatePlan(request Request, limits Limits) error {
	if limits.Validate() != nil || !utf8.Valid(request.Plan) || !validIdentifier(request.TaskID) || !validIdentifier(request.IdempotencyKey) || len(request.Plan) == 0 || len(request.Plan) > limits.MaxPlanBytes ||
		!digestPattern.MatchString(request.PlanDigest) || !digestPattern.MatchString(request.InputDigest) {
		return ErrInvalidPlan
	}
	sum := sha256.Sum256(request.Plan)
	if hex.EncodeToString(sum[:]) != request.PlanDigest {
		return ErrPlanDigestMismatch
	}
	decoder := json.NewDecoder(bytes.NewReader(request.Plan))
	decoder.UseNumber()
	if _, err := readUniqueJSONValue(decoder, 0); err != nil {
		return ErrInvalidPlan
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrInvalidPlan
	}
	var plan prerendercontract.Plan
	typed := json.NewDecoder(bytes.NewReader(request.Plan))
	typed.DisallowUnknownFields()
	if err := typed.Decode(&plan); err != nil {
		return ErrInvalidPlan
	}
	if err := typed.Decode(&trailing); err != io.EOF {
		return ErrInvalidPlan
	}
	if plan.Version != RenderPlanVersion || plan.InputDigest != request.InputDigest || prerendercontract.ValidatePlan(plan) != nil ||
		!planReferencesWithinLimits(plan, limits) {
		return ErrInvalidPlan
	}
	return nil
}

func planReferencesWithinLimits(plan prerendercontract.Plan, limits Limits) bool {
	// Two slots are reserved for the document and its artifact manifest. Every
	// referenced package/asset file is bounded before any Core read or staging.
	count := 2
	var total int64
	add := func(size int64) bool {
		if size <= 0 || size > limits.MaxArtifactBytes || size > limits.MaxTotalBytes-total {
			return false
		}
		total += size
		count++
		return count <= limits.MaxArtifacts
	}
	for _, feature := range plan.Features {
		for _, file := range feature.Files {
			if !add(file.Size) {
				return false
			}
		}
	}
	for _, asset := range plan.Assets {
		if !add(asset.Size) {
			return false
		}
	}
	return true
}

// readUniqueJSONValue rejects duplicate object keys at every depth. Standard
// encoding/json decoding otherwise silently accepts duplicates, making signed
// or digested plans ambiguous to different consumers.
func readUniqueJSONValue(decoder *json.Decoder, depth int) (any, error) {
	if depth > 64 {
		return nil, ErrInvalidPlan
	}
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	delim, isDelim := token.(json.Delim)
	if !isDelim {
		return token, nil
	}
	switch delim {
	case '{':
		object := make(map[string]any)
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, ErrInvalidPlan
			}
			if _, exists := object[key]; exists {
				return nil, ErrInvalidPlan
			}
			value, err := readUniqueJSONValue(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			object[key] = value
		}
		closing, err := decoder.Token()
		if err != nil || closing != json.Delim('}') {
			return nil, ErrInvalidPlan
		}
		return object, nil
	case '[':
		array := make([]any, 0)
		for decoder.More() {
			value, err := readUniqueJSONValue(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			array = append(array, value)
		}
		closing, err := decoder.Token()
		if err != nil || closing != json.Delim(']') {
			return nil, ErrInvalidPlan
		}
		return array, nil
	default:
		return nil, ErrInvalidPlan
	}
}

// ValidateResult checks that a completed artifact set is bounded, unique,
// checksummed, and tied to this exact input digest. It does not activate it.
func ValidateResult(limits Limits, expectedInputDigest string, result Result) error {
	if limits.Validate() != nil || !digestPattern.MatchString(expectedInputDigest) || !validIdentifier(result.Manifest.FileID) ||
		result.Manifest.ContentType != prerendercontract.ArtifactMediaType ||
		result.InputDigest != expectedInputDigest || len(result.Artifacts)+1 > limits.MaxArtifacts {
		return invalidResultAt("result_envelope")
	}
	seen := make(map[string]struct{}, len(result.Artifacts)+1)
	artifacts := make([]Artifact, 0, len(result.Artifacts)+1)
	artifacts = append(artifacts, result.Manifest)
	artifacts = append(artifacts, result.Artifacts...)
	var total int64
	documentCount := 0
	for _, artifact := range artifacts {
		if !validIdentifier(artifact.FileID) {
			return invalidResultAt("artifact_file_id")
		}
		if !digestPattern.MatchString(artifact.Checksum) {
			return invalidResultAt("artifact_checksum")
		}
		if !validArtifactContentType(artifact.ContentType) {
			return invalidResultAt("artifact_content_type")
		}
		if artifact.Size <= 0 || artifact.Size > limits.MaxArtifactBytes {
			return invalidResultAt("artifact_size")
		}
		if artifact.Size > limits.MaxTotalBytes-total {
			return invalidResultAt("artifact_total_size")
		}
		if mediaType, _, _ := mime.ParseMediaType(artifact.ContentType); mediaType == "text/html" {
			documentCount++
		}
		if _, duplicate := seen[artifact.FileID]; duplicate {
			return invalidResultAt("duplicate_file_id")
		}
		seen[artifact.FileID] = struct{}{}
		total += artifact.Size
	}
	if documentCount != 1 {
		return invalidResultAt("document_count")
	}
	return nil
}

func validArtifactContentType(value string) bool {
	if value == "" || len(value) > 127 || strings.ContainsAny(value, "\r\n") {
		return false
	}
	mediaType, parameters, err := mime.ParseMediaType(value)
	if err != nil || mediaType == "" {
		return false
	}
	switch mediaType {
	case "text/html", "text/css", "text/javascript", "application/javascript", "application/json",
		"application/octet-stream", prerendercontract.ArtifactMediaType,
		"image/jpeg", "image/png", "image/webp", "image/avif", "image/gif",
		"font/woff", "font/woff2", "application/font-woff":
	default:
		return false
	}
	if len(parameters) == 0 {
		return true
	}
	return len(parameters) == 1 && parameters["charset"] == "utf-8" &&
		(mediaType == "text/html" || mediaType == "text/css" || mediaType == "text/javascript" || mediaType == "application/javascript")
}

func validIdentifier(value string) bool { return identifierPattern.MatchString(value) }

func PlanDigest(plan []byte) string {
	sum := sha256.Sum256(plan)
	return hex.EncodeToString(sum[:])
}
