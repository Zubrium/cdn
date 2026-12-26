package pkg

const PayloadVersion = 1

// Payload stores one global form schema. It deliberately carries no
// snapshot_id: form identity is the globally unique key and generated ID.
type Payload struct {
	ID      string         `json:"id"`
	Key     string         `json:"key"`
	Version int64          `json:"version"`
	Fields  map[string]any `json:"fields"`
}

// KeyIndex maps a globally unique schema key to the schema's stable ID.
type KeyIndex struct {
	ID string `json:"id"`
}
