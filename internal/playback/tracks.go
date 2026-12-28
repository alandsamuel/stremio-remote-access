package playback

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"stremio-remote/internal/contract"
)

type pageTrack struct {
	ID       string `json:"id"`
	Lang     string `json:"lang"`
	Language string `json:"language"` // English name without the country, used only for sorting
	Label    string `json:"label"`
	Origin   string `json:"origin"`
	Selected bool   `json:"selected"`
}

const (
	rankEnglish = iota
	rankJapanese
	rankOther
	rankUnknown
)

func languageRank(lang string) int {
	base, _, _ := strings.Cut(strings.ReplaceAll(strings.ToLower(lang), "_", "-"), "-")
	switch base {
	case "en", "eng":
		return rankEnglish
	case "ja", "jpn":
		return rankJapanese
	case "", "und":
		return rankUnknown
	default:
		return rankOther
	}
}

// languageKey is equal for every track of one language, whatever code or country it declares.
func languageKey(t pageTrack) string {
	rank := languageRank(t.Lang)
	if rank != rankOther {
		return fmt.Sprint(rank)
	}
	return fmt.Sprint(rank) + strings.ToLower(cmp.Or(t.Language, t.Lang))
}

// displayTracks puts embedded tracks before addon tracks, and inside each group orders them
// English, Japanese, others by name, undeclared. Tracks of one language keep the file's order.
func displayTracks(embedded, addon []pageTrack) []contract.Track {
	tracks := make([]contract.Track, 0, len(embedded)+len(addon))
	tracks = appendSorted(tracks, embedded, contract.SourceEmbedded)
	return appendSorted(tracks, addon, contract.SourceAddon)
}

func appendSorted(out []contract.Track, tracks []pageTrack, source contract.TrackSource) []contract.Track {
	sorted := slices.Clone(tracks)
	slices.SortStableFunc(sorted, func(a, b pageTrack) int {
		return strings.Compare(languageKey(a), languageKey(b))
	})
	numberDuplicates(sorted)
	for _, t := range sorted {
		track := contract.Track{ID: t.ID, Lang: t.Lang, Label: t.Label, Source: source, Selected: t.Selected}
		if source == contract.SourceAddon {
			track.Addon = t.Origin
		}
		out = append(out, track)
	}
	return out
}

// numberDuplicates changes labels that would look the same on the phone: "SDH", "SDH (2)",
// or "Track 1", "Track 2" when the file gives no label at all.
func numberDuplicates(tracks []pageTrack) {
	key := func(t pageTrack, label string) string {
		return strings.Join([]string{languageKey(t), t.Origin, strings.ToLower(label)}, "\x00")
	}
	total := make(map[string]int)
	for _, t := range tracks {
		total[key(t, t.Label)]++
	}
	seen := make(map[string]int)
	for i, t := range tracks {
		original := key(t, t.Label)
		if total[original] < 2 {
			continue
		}
		for {
			seen[original]++
			label := numbered(t.Label, seen[original])
			if label == t.Label || total[key(t, label)] == 0 {
				tracks[i].Label = label
				break
			}
		}
	}
}

func numbered(label string, n int) string {
	switch {
	case label == "":
		return fmt.Sprintf("Track %d", n)
	case n == 1:
		return label
	default:
		return fmt.Sprintf("%s (%d)", label, n)
	}
}
