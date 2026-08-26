package logsobj

import (
	"fmt"
	"slices"

	"github.com/grafana/loki/v3/pkg/dataobj/sections/streams"
)

// RankedStream is one unique label set after ranking.
type RankedStream struct {
	Stream streams.Stream
	Key    streams.SortKey
}

// Shard returns the stream's physical shard bucket.
func (s RankedStream) Shard() uint32 { return uint32(s.Stream.ShardBucket) }

// MultiSourceRankedStreams assigns dense IDs 1..N in SortKey order to unique label
// sets from one or more source stream maps. Equal streams from two sources share
// one ID so a merge by remapped stream ID timestamp-interleaves them.
type MultiSourceRankedStreams struct {
	orderedStreams []RankedStream    // index = new ID (1..N); [0] unused
	mappings       []map[int64]int64 // per source: old stream ID -> new ID
}

// RankMixedStreams extracts uniques streams from all sources, sorts them by SortKey,
// and assigns IDs according to rank. sources[i] is the localID -> stream map for one
// input object.
func RankMixedStreams(schemaLabels []string, sources ...map[int64]streams.Stream) (*MultiSourceRankedStreams, error) {
	type uniqStream struct {
		key    streams.SortKey
		stream streams.Stream
	}
	type localRef struct {
		sourceIdx int
		localID   int64
		labelsKey string
	}

	byLabels := make(map[string]*uniqStream)
	var allRefs []localRef
	for sourceIdx, src := range sources {
		for localID, s := range src {
			schemaKey, err := ComputeSchemaKey(s.Labels, schemaLabels)
			if err != nil {
				return nil, fmt.Errorf("computing schema key for source %d: %w", sourceIdx, err)
			}

			key := streams.NewSortKey(s.Labels, schemaKey)
			lk := s.Labels.String()
			if _, ok := byLabels[lk]; !ok {
				byLabels[lk] = &uniqStream{key: key, stream: s}
			}
			allRefs = append(allRefs, localRef{sourceIdx: sourceIdx, localID: localID, labelsKey: lk})
		}
	}

	unique := make([]uniqStream, 0, len(byLabels))
	for _, u := range byLabels {
		unique = append(unique, *u)
	}
	slices.SortFunc(unique, func(a, b uniqStream) int {
		return streams.CompareSortKey(a.key, b.key)
	})

	ranks := &MultiSourceRankedStreams{
		orderedStreams: make([]RankedStream, len(unique)+1),
		mappings:       make([]map[int64]int64, len(sources)),
	}
	for i := range ranks.mappings {
		ranks.mappings[i] = make(map[int64]int64)
	}

	labelToID := make(map[string]int64, len(unique))
	for i, u := range unique {
		id := int64(i + 1)
		labelToID[u.stream.Labels.String()] = id
		s := u.stream
		s.ID = id
		ranks.orderedStreams[id] = RankedStream{Stream: s, Key: u.key}
	}
	for _, r := range allRefs {
		ranks.mappings[r.sourceIdx][r.localID] = labelToID[r.labelsKey]
	}
	return ranks, nil
}

// ByID returns the stream assigned to new ID id.
func (r *MultiSourceRankedStreams) ByID(id int64) RankedStream {
	return r.orderedStreams[id]
}

// Remap returns the old-to-new ID map for one source.
func (r *MultiSourceRankedStreams) Remap(sourceIdx int) map[int64]int64 {
	return r.mappings[sourceIdx]
}

// Resolve returns the ranked stream for a source's local stream ID.
func (r *MultiSourceRankedStreams) Resolve(sourceIdx int, localID int64) RankedStream {
	return r.ByID(r.mappings[sourceIdx][localID])
}

// Streams returns ranked streams in ID order (1..N).
func (r *MultiSourceRankedStreams) Streams() []streams.Stream {
	out := make([]streams.Stream, 0, len(r.orderedStreams)-1)
	for id := 1; id < len(r.orderedStreams); id++ {
		out = append(out, r.orderedStreams[id].Stream)
	}
	return out
}
