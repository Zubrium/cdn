package productconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"

	core "github.com/Zubrium/core/v3/presentation/lib"
)

// canonicalJSON normalizes object keys as jsonencode in HCL does.
func canonicalJSON(raw []byte) (string, error) {
	var value any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&value); err != nil {
		return "", err
	}
	var extra any
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		return "", core.ErrConfigurationRejected
	}
	b, err := json.Marshal(value)
	return string(b), err
}
