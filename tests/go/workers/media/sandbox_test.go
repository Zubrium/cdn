package media

import (
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zubrium/cdn/pkg/contracts/dockerexecutor"
	mediaprofile "github.com/Zubrium/cdn/pkg/contracts/media"
)

func TestSandboxUsesPrivateStagingOwner(t *testing.T) {
	sandbox := &DockerSandbox{config: DockerSandboxConfig{Image: "test-image"}}
	args := sandbox.containerArgs("/bin/sh", "/private/staging")
	option := func(name string) string {
		t.Helper()
		for i := 0; i+1 < len(args); i++ {
			if args[i] == name {
				return args[i+1]
			}
		}
		t.Fatalf("missing sandbox option %s", name)
		return ""
	}
	if got, want := option("--user"), strconv.Itoa(os.Geteuid())+":"+strconv.Itoa(os.Getegid()); got != want {
		t.Fatalf("sandbox user = %q, want staging owner %q", got, want)
	}
	if option("--cap-drop") != "ALL" || option("--network") != "none" || option("--volume") != "/private/staging:/work:rw" {
		t.Fatalf("sandbox isolation options changed: %v", args)
	}
}

func TestFFmpegArgsBoundDecoderFilterAndEncoderThreads(t *testing.T) {
	tests := []struct {
		name       string
		profile    mediaprofile.Profile
		outputName string
		wantTail   []string
	}{
		{
			name:       "raster rendition",
			profile:    mediaprofile.Profile{Accept: "raster-image", Renditions: []mediaprofile.Rendition{{Name: "card", Width: 480, Height: 320}}},
			outputName: "card",
			wantTail:   []string{"-vf", "scale=480:320:force_original_aspect_ratio=decrease", "-frames:v", "1", "-an", "-threads", "1", "-c:v", "libwebp", "-f", "image2"},
		},
		{
			name:       "video rendition",
			profile:    mediaprofile.Profile{Accept: "video", Video: &mediaprofile.Video{MaxWidth: 1280, MaxHeight: 720, Poster: "poster"}},
			outputName: "video",
			wantTail:   []string{"-vf", "scale=1280:720:force_original_aspect_ratio=decrease", "-fps_mode", "passthrough", "-frames:v", "38", "-threads", "1", "-c:v", "libx264", "-c:a", "aac", "-f", "mp4"},
		},
		{
			name:       "video poster",
			profile:    mediaprofile.Profile{Accept: "video", Video: &mediaprofile.Video{MaxWidth: 1280, MaxHeight: 720, Poster: "poster"}},
			outputName: "poster",
			wantTail:   []string{"-vf", "scale=640:-2", "-frames:v", "1", "-an", "-threads", "1", "-c:v", "libwebp", "-f", "image2"},
		},
	}

	limits := ffmpegLimits{maxPixels: 8192, maxStreams: 4, maxFrames: 37}
	wantPrefix := []string{"-nostdin", "-hide_banner", "-v", "error", "-protocol_whitelist", "file,pipe",
		"-max_pixels", "8192", "-max_streams", "4", "-filter_threads", "1", "-threads", "1", "-i", "/work/source.input"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _, err := ffmpegArgs(tt.profile, tt.outputName, limits)
			if err != nil {
				t.Fatalf("ffmpegArgs() error = %v", err)
			}
			want := append(append([]string(nil), wantPrefix...), tt.wantTail...)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("ffmpegArgs() = %#v, want %#v", got, want)
			}
		})
	}
}

func TestParseVideoFrameCount(t *testing.T) {
	for _, test := range []struct {
		name    string
		input   string
		want    int64
		wantErr bool
	}{
		{name: "count", input: "12\n", want: 12},
		{name: "zero", input: "0", want: 0},
		{name: "missing", input: "", wantErr: true},
		{name: "unknown", input: "N/A", wantErr: true},
		{name: "multiple lines", input: "2\n3", wantErr: true},
		{name: "negative", input: "-1", wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := parseVideoFrameCount(test.input)
			if (err != nil) != test.wantErr || got != test.want {
				t.Fatalf("parseVideoFrameCount(%q) = %d, %v; want %d, error=%t", test.input, got, err, test.want, test.wantErr)
			}
		})
	}
}

func TestValidateSandboxConfigRequiresExplicitMediaResourceBounds(t *testing.T) {
	staging := t.TempDir()
	if err := os.Chmod(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	config := DockerSandboxConfig{
		Image: "ffmpeg@sha256:" + strings.Repeat("a", 64), Executor: mediaTestExecutor(t), StagingRoot: staging,
		CPUs: "1", MemoryLimitBytes: 256 << 20, PIDsLimit: 16,
		MaxInputBytes: 4 << 20, MaxOutputBytes: 4 << 20, Timeout: time.Minute,
	}
	if err := validateSandboxConfig(config); err == nil {
		t.Fatal("sandbox config without explicit pixel, stream, and frame limits was accepted")
	}
	config.MaxPixels, config.MaxStreams, config.MaxFrames = 4096, 4, 300
	if err := validateSandboxConfig(config); err != nil {
		t.Fatalf("sandbox config with explicit resource bounds was rejected: %v", err)
	}
	config.Image = "sha256:" + strings.Repeat("a", 64)
	if err := validateSandboxConfig(config); err != nil {
		t.Fatalf("sandbox config with an immutable local image ID was rejected: %v", err)
	}
	config.MaxFrames = maxConfiguredFrames
	if err := validateSandboxConfig(config); err == nil {
		t.Fatal("sandbox config with overflowing max_frames was accepted")
	}
}

func mediaTestExecutor(t *testing.T) dockerexecutor.Config {
	t.Helper()
	directory := t.TempDir()
	config := dockerexecutor.Config{
		Binary: "/usr/bin/docker", Host: "tcp://executor.example.invalid:2376",
		CACertFile: directory + "/ca.pem", ClientCertFile: directory + "/client.pem", ClientKeyFile: directory + "/client-key.pem",
	}
	for index, path := range []string{config.CACertFile, config.ClientCertFile, config.ClientKeyFile} {
		mode := os.FileMode(0o644)
		if index == 2 {
			mode = 0o600
		}
		if err := os.WriteFile(path, []byte("test material"), mode); err != nil {
			t.Fatal(err)
		}
	}
	return config
}

func TestValidateSandboxConfigRejectsImplicitLocalDockerEngine(t *testing.T) {
	staging := t.TempDir()
	if err := os.Chmod(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	config := DockerSandboxConfig{
		Image: "ffmpeg@sha256:" + strings.Repeat("a", 64), StagingRoot: staging,
		CPUs: "1", MemoryLimitBytes: 256 << 20, PIDsLimit: 16,
		MaxInputBytes: 4 << 20, MaxOutputBytes: 4 << 20, MaxPixels: 4096, MaxStreams: 4,
		MaxFrames: 300, Timeout: time.Minute,
	}
	if err := validateSandboxConfig(config); err == nil {
		t.Fatal("sandbox config without a dedicated mTLS executor was accepted")
	}
}
