package shopmanifest

type Source struct {
	Owner          string `json:"owner"`
	Repository     string `json:"repository"`
	RepositoryID   int64  `json:"repository_id"`
	InstallationID int64  `json:"installation_id"`
}
type Release struct {
	ID         int64          `json:"id"`
	Tag        string         `json:"tag"`
	Prerelease bool           `json:"prerelease"`
	Features   []AssetFeature `json:"features"`
	Error      string         `json:"error,omitempty"`
}
type AssetFeature struct {
	Feature
	AssetID int64 `json:"asset_id"`
	Size    int64 `json:"size"`
}
type Catalog struct {
	Source   Source    `json:"source"`
	Releases []Release `json:"releases"`
}
