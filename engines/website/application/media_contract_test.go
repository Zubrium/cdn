package application

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zubrium/cdn/engines/website/application/platform"
	media "github.com/Zubrium/cdn/pkg/contracts/media"
	"github.com/google/uuid"
)

func TestMediaReconciliationUsesWorkerContract(t *testing.T) {
	record := mediaJobRecord{ProfileDigest: strings.Repeat("a", 64), ProcessorVersion: "ffmpeg-7.1-web019", Fingerprint: strings.Repeat("b", 64)}
	output := media.WorkResult{Version: media.WorkContractVersion, Ready: true, OutputName: "original", FileID: uuid.NewString(), Checksum: strings.Repeat("c", 64), ContentType: "image/png", Size: 100, ProfileDigest: record.ProfileDigest, ProcessorVersion: record.ProcessorVersion, Fingerprint: record.Fingerprint}
	task := platform.TaskResult{State: "succeeded", WorkflowID: uuid.New(), TaskID: uuid.New()}
	for _, version := range []int{media.WorkContractVersion, media.WorkContractVersion + 1} {
		output.Version = version
		raw, err := json.Marshal(output)
		if err != nil {
			t.Fatal(err)
		}
		task.Result = raw
		got, err := parseMediaWorkerResult(task, record, "original", task.WorkflowID, task.TaskID, 4096)
		if version == media.WorkContractVersion {
			if err != nil || got.FileID != output.FileID {
				t.Fatalf("current result rejected: %v", err)
			}
		} else if err == nil {
			t.Fatal("unknown version accepted")
		}
	}
}
