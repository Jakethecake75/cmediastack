package playback

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// A chosen sound is the one a conversion carries (ADR-0086): its index is
// mapped, re-encoded when the browser cannot decode it, and a track the file
// does not have is refused rather than guessed at.
func TestAChosenAudioTrackIsTheOneConverted(t *testing.T) {
	film := Probe{
		Container: "matroska,webm", Duration: 2 * time.Hour,
		Video: []VideoStream{{Index: 0, Codec: "h264", Width: 1920, Height: 1080, BitDepth: 8}},
		Audio: []AudioStream{
			{Index: 1, Codec: "aac", Language: "ger", Default: true},
			{Index: 2, Codec: "ac3", Language: "eng"},
		},
	}
	chosen, err := ChooseAudio(film, 2)
	if err != nil {
		t.Fatal(err)
	}
	plan := PlanConvert(chosen, ChromeLike, AudioAAC)
	if plan.AudioIndex != 2 || !plan.ReencodeAudio {
		t.Errorf("plan carries %d, re-encoded %v; want 2, true", plan.AudioIndex, plan.ReencodeAudio)
	}
	if args := convertArgs(plan, "aac", StreamOptions{}); !slices.Contains(args, "0:2") || slices.Contains(args, "0:1") {
		t.Errorf("ffmpeg maps the wrong sound: %v", args)
	}
	if !film.Audio[0].Default || film.Audio[1].Default {
		t.Error("choosing changed the probe it was given")
	}
	if _, err := ChooseAudio(film, 0); !errors.Is(err, ErrNoSuchAudioTrack) {
		t.Errorf("the video's index was accepted as a sound: %v", err)
	}
}
