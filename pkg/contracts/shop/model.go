package shop

import (
	"github.com/Zubrium/cdn/pkg/contracts/shopmanifest"
	"time"
)

type Source struct {
	ID                  string              `json:"id"`
	GitHub              shopmanifest.Source `json:"github"`
	Enabled             bool                `json:"enabled"`
	PollIntervalSeconds int64               `json:"poll_interval_seconds"`
	NextCheck           time.Time           `json:"next_check"`
	ScanID              string              `json:"scan_id,omitempty"`
	LastError           string              `json:"last_error,omitempty"`
	Revision            int64               `json:"revision"`
}
type SourceInput struct {
	Owner               string `json:"owner"`
	Repository          string `json:"repository"`
	PollIntervalSeconds int64  `json:"poll_interval_seconds"`
}
type Release struct {
	SourceID string            `json:"source_id"`
	ScanID   string            `json:"scan_id"`
	Blocked  map[string]string `json:"blocked,omitempty"`
	shopmanifest.Release
}
type Policy struct {
	Key          string `json:"key"`
	Enabled      bool   `json:"enabled"`
	Channel      string `json:"channel"`
	MinInclusive string `json:"min_inclusive"`
	MaxExclusive string `json:"max_exclusive"`
	Revision     int64  `json:"revision"`
}
type Ownership struct {
	Key      string `json:"key"`
	SourceID string `json:"source_id"`
	Revision int64  `json:"revision"`
}
type Observed struct {
	SourceID string `json:"source_id"`
	Key      string `json:"key"`
	Version  string `json:"version"`
	SHA256   string `json:"sha256"`
}
type ImportItem struct {
	ID           string                    `json:"id"`
	SourceID     string                    `json:"source_id"`
	ReleaseID    int64                     `json:"release_id"`
	Feature      shopmanifest.AssetFeature `json:"feature"`
	State        string                    `json:"state"`
	FileID       string                    `json:"file_id,omitempty"`
	WebsiteJobID string                    `json:"website_job_id,omitempty"`
	Error        string                    `json:"error,omitempty"`
	Revision     int64                     `json:"revision"`
}

func ValidatePolicy(p Policy) error {
	if !shopmanifest.ValidKey(p.Key) || !shopmanifest.ValidVersion(p.MinInclusive) || !shopmanifest.ValidVersion(p.MaxExclusive) || (p.Channel != "stable" && p.Channel != "prerelease") {
		return ErrInvalid
	}
	c, _ := shopmanifest.Compare(p.MinInclusive, p.MaxExclusive)
	if c >= 0 {
		return ErrInvalid
	}
	return nil
}
