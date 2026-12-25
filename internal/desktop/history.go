package desktop

import (
	"cmp"
	"slices"
	"time"
)

const historyAge = 30 * 24 * time.Hour

// history has the same content and limits as the macOS App's.
type history struct {
	Samples   []sample   `json:"storageSamples"`
	Incidents []incident `json:"incidents"`
}

type sample struct {
	At       int64    `json:"capturedAt"` // milliseconds since 1970
	Health   Health   `json:"health"`
	Sessions *int     `json:"managedSessions,omitempty"`
	Original int64    `json:"logicalBytes"`
	OnDisk   int64    `json:"physicalBytes"`
	Read     *float64 `json:"readBytesPerSecond,omitempty"`
	Written  *float64 `json:"writtenBytesPerSecond,omitempty"`
}

type incident struct {
	Kind      string `json:"occurrenceID"`
	Since     int64  `json:"since"`
	Recovered int64  `json:"recoveredAt,omitempty"`
}

// record keeps the newest sample of each minute and reports a new minute.
func (h *history) record(next sample) bool {
	if last := len(h.Samples) - 1; last >= 0 && h.Samples[last].At/60_000 == next.At/60_000 {
		h.Samples[last] = next
		return false
	}
	h.Samples = append(h.Samples, next)
	h.thin(next.At)
	return true
}

// thin keeps one sample a minute for 6 hours, one per 15 minutes for 7 days
// and one an hour after that.
func (h *history) thin(now int64) {
	oldest := now - historyAge.Milliseconds()
	slices.SortStableFunc(h.Samples, func(a, b sample) int { return cmp.Compare(a.At, b.At) })
	kept, bucket := h.Samples[:0], [2]int64{}
	for _, one := range h.Samples {
		if one.At < oldest || one.At > now+60_000 {
			continue
		}
		width := time.Hour
		switch age := time.Duration(now-one.At) * time.Millisecond; {
		case age <= 6*time.Hour:
			width = time.Minute
		case age <= 7*24*time.Hour:
			width = 15 * time.Minute
		}
		this := [2]int64{width.Milliseconds(), one.At / width.Milliseconds()}
		if len(kept) > 0 && this == bucket {
			kept[len(kept)-1] = one
			continue
		}
		kept, bucket = append(kept, one), this
	}
	h.Samples = kept
	h.Incidents = slices.DeleteFunc(h.Incidents, func(one incident) bool {
		return one.Recovered != 0 && one.Recovered < oldest
	})
	if extra := len(h.Incidents) - 200; extra > 0 {
		h.Incidents = h.Incidents[extra:]
	}
}

// open reports whether an incident has not ended yet.
func (h *history) open() bool {
	return slices.ContainsFunc(h.Incidents, func(one incident) bool { return one.Recovered == 0 })
}

func (h *history) begin(kind string, since time.Time) {
	h.Incidents = append(h.Incidents, incident{Kind: kind, Since: since.UnixMilli()})
}

func (h *history) end(now time.Time) {
	for index := range h.Incidents {
		if h.Incidents[index].Recovered == 0 {
			h.Incidents[index].Recovered = now.UnixMilli()
		}
	}
}

// between returns the samples of the last span, at most limit of them. Sizes
// keep the last value of each group; speeds are averaged over it.
func (h *history) between(now time.Time, span time.Duration, limit int) []sample {
	from := now.Add(-span).UnixMilli()
	first, _ := slices.BinarySearchFunc(h.Samples, from, func(one sample, at int64) int { return cmp.Compare(one.At, at) })
	samples := h.Samples[first:]
	if len(samples) <= limit {
		return slices.Clone(samples)
	}
	thinned := make([]sample, limit)
	for index := range thinned {
		group := samples[len(samples)*index/limit : len(samples)*(index+1)/limit]
		one := group[len(group)-1]
		one.Read = mean(group, func(s sample) *float64 { return s.Read })
		one.Written = mean(group, func(s sample) *float64 { return s.Written })
		thinned[index] = one
	}
	return thinned
}

func mean(samples []sample, value func(sample) *float64) *float64 {
	var sum float64
	var count int
	for _, one := range samples {
		if v := value(one); v != nil {
			sum += *v
			count++
		}
	}
	if count == 0 {
		return nil
	}
	sum /= float64(count)
	return &sum
}
