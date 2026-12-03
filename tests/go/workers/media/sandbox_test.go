package media

import (
	"reflect"
	"testing"

	mediaprofile "github.com/Zubrium/cdn/pkg/contracts/media"
)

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
			wantTail:   []string{"-vf", "scale=1280:720:force_original_aspect_ratio=decrease", "-threads", "1", "-c:v", "libx264", "-c:a", "aac", "-f", "mp4"},
		},
		{
			name:       "video poster",
			profile:    mediaprofile.Profile{Accept: "video", Video: &mediaprofile.Video{MaxWidth: 1280, MaxHeight: 720, Poster: "poster"}},
			outputName: "poster",
			wantTail:   []string{"-vf", "scale=640:-2", "-frames:v", "1", "-an", "-threads", "1", "-c:v", "libwebp", "-f", "image2"},
		},
	}

	wantPrefix := []string{"-nostdin", "-hide_banner", "-v", "error", "-protocol_whitelist", "file,pipe", "-filter_threads", "1", "-threads", "1", "-i", "/work/source.input"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _, err := ffmpegArgs(tt.profile, tt.outputName)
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
