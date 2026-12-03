package prerender

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/Zubrium/cdn/pkg/contracts"
	prerendercontract "github.com/Zubrium/cdn/pkg/contracts/prerender"
)

// ResolvedPlanInputs contains only Core bytes whose observed metadata and body
// checksum match the immutable references in the validated plan.
type ResolvedPlanInputs struct {
	Files map[string][]byte
}

// LoadPlanInputs reads every feature and page asset through the worker's scoped
// Core file capability. It verifies both the returned metadata and the bytes;
// it never accepts a path, bucket or storage key from the plan.
func LoadPlanInputs(ctx context.Context, request Request, limits Limits, reader contracts.CoreFileReader) (ResolvedPlanInputs, error) {
	if ctx == nil || reader == nil {
		return ResolvedPlanInputs{}, ErrInputUnavailable
	}
	if err := ctx.Err(); err != nil {
		return ResolvedPlanInputs{}, err
	}
	if err := ValidatePlan(request, limits); err != nil {
		return ResolvedPlanInputs{}, err
	}
	var plan prerendercontract.Plan
	decoder := json.NewDecoder(bytes.NewReader(request.Plan))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&plan); err != nil {
		return ResolvedPlanInputs{}, ErrInvalidPlan
	}
	resolved := ResolvedPlanInputs{Files: make(map[string][]byte)}
	for _, feature := range plan.Features {
		for _, reference := range feature.Files {
			if err := loadPinnedFile(ctx, reader, reference.FileID, reference.Path, reference.MediaType, reference.SHA256,
				reference.Size, limits, resolved.Files); err != nil {
				return ResolvedPlanInputs{}, err
			}
		}
	}
	for _, reference := range plan.Assets {
		if err := loadPinnedFile(ctx, reader, reference.FileID, reference.Path, reference.MediaType, reference.SHA256,
			reference.Size, limits, resolved.Files); err != nil {
			return ResolvedPlanInputs{}, err
		}
	}
	return resolved, nil
}

func loadPinnedFile(ctx context.Context, reader contracts.CoreFileReader, fileID, path, contentType, checksum string,
	size int64, limits Limits, resolved map[string][]byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if fileID == "" || path == "" || contentType == "" || checksum == "" || size <= 0 || size > limits.MaxArtifactBytes {
		return ErrInvalidPlan
	}
	if _, duplicate := resolved[fileID]; duplicate {
		return ErrInvalidPlan
	}
	body, observed, err := reader.ReadFile(ctx, fileID)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("%w: read %s: %v", ErrInputUnavailable, fileID, err)
	}
	if body == nil {
		return fmt.Errorf("%w: empty stream for %s", ErrInputUnavailable, fileID)
	}
	if observed.ID != fileID || observed.ContentType != contentType || observed.SHA256 != checksum || observed.Size != size {
		_ = body.Close()
		return fmt.Errorf("%w: Core metadata for %s", ErrInputMismatch, fileID)
	}
	data, readErr := readCoreFile(ctx, body, size)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if readErr != nil {
		if errors.Is(readErr, ErrInputMismatch) {
			return fmt.Errorf("%w: body size for %s", ErrInputMismatch, fileID)
		}
		return fmt.Errorf("%w: stream %s: %v", ErrInputUnavailable, fileID, readErr)
	}
	if int64(len(data)) != size {
		return fmt.Errorf("%w: size for %s", ErrInputMismatch, fileID)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != checksum {
		return fmt.Errorf("%w: checksum for %s", ErrInputMismatch, fileID)
	}
	resolved[fileID] = data
	return nil
}

func readCoreFile(ctx context.Context, body io.ReadCloser, expectedSize int64) ([]byte, error) {
	closed := make(chan struct{})
	monitorDone := make(chan struct{})
	go func() {
		defer close(monitorDone)
		select {
		case <-ctx.Done():
			_ = body.Close()
		case <-closed:
		}
	}()
	data, readErr := io.ReadAll(io.LimitReader(body, expectedSize+1))
	close(closed)
	<-monitorDone
	closeErr := body.Close()
	if readErr != nil {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if int64(len(data)) > expectedSize {
		return nil, ErrInputMismatch
	}
	return data, nil
}
