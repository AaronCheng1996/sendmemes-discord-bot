// Turning a pool of downloaded files into Discord messages. The two
// functions here have opposite contracts and are not interchangeable:
//
//   - fitToLimit is a selector: one message worth of files, shuffled, the
//     rest discarded. Scheduled sends use it, since they are a sample.
//   - chunkOrdered is a packer: as many messages as the pool needs, in
//     order, discarding only a file too large to travel alone. Full-album
//     posts use it.
//
// Most historical bugs in this package were one used where the other
// belonged, so check which one a new code path needs.

package discord

import (
	"math/rand"

	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
)

// fileEntry is an already-downloaded image file, kept in memory so that
// fitToLimit can inspect sizes and reassemble the final Discord file list
// without extra network round-trips.
type fileEntry struct {
	data    []byte
	name    string
	isCover bool
}

func (f fileEntry) size() int { return len(f.data) }

// fitToLimit picks one message worth of files out of pool and discards the rest.
// It is the sampling half of the pair — chunkOrdered is the packing half, for
// callers that must post everything.
//
// The album cover leads the selection when there is one, then shuffled
// candidates fill up to targetCount. While the selection is over maxBytes the
// largest non-cover file is evicted and the next candidate takes its place, so
// a batch of big images degrades into fewer images rather than none.
//
// Returns nil only when not one file fits on its own.
func fitToLimit(l logger.Interface, pool []fileEntry, targetCount, maxBytes int) []fileEntry {
	if len(pool) == 0 {
		return nil
	}

	// Partition: cover (first match) vs. non-cover candidates.
	var cover *fileEntry
	candidates := make([]fileEntry, 0, len(pool))
	for i := range pool {
		if pool[i].isCover && cover == nil {
			cp := pool[i]
			cover = &cp
		} else {
			candidates = append(candidates, pool[i])
		}
	}

	// A cover bigger than the budget can never be sent, and pinning it drags the
	// message down with it: every candidate gets evicted below trying to make
	// room that does not exist, and the message ends up empty even though
	// ordinary images would have fitted. Drop it before selecting anything.
	if cover != nil && cover.size() > maxBytes {
		l.Warn("fitToLimit: cover %q (%d bytes) is over the %d-byte budget, selecting without it", cover.name, cover.size(), maxBytes)
		cover = nil
	}

	// Shuffle for random selection order from the start.
	rand.Shuffle(len(candidates), func(i, j int) {
		candidates[i], candidates[j] = candidates[j], candidates[i]
	})

	// Build initial selection: cover + first (targetCount−1) shuffled candidates.
	selected := make([]fileEntry, 0, targetCount)
	totalBytes := 0
	if cover != nil {
		selected = append(selected, *cover)
		totalBytes += cover.size()
	}
	nextIdx := 0
	for nextIdx < len(candidates) && len(selected) < targetCount {
		selected = append(selected, candidates[nextIdx])
		totalBytes += candidates[nextIdx].size()
		nextIdx++
	}

	// Single loop: trim if over limit, refill from next in shuffled order.
	for {
		if totalBytes <= maxBytes {
			// Condition 1: full and within limit. Condition 2: pool exhausted.
			if len(selected) == targetCount || nextIdx >= len(candidates) {
				break
			}
			// Room for more; add next candidate from shuffled order.
			selected = append(selected, candidates[nextIdx])
			totalBytes += candidates[nextIdx].size()
			nextIdx++
			continue
		}

		// Over limit: remove the largest non-cover image.
		maxIdx, maxSz := -1, 0
		for j, fe := range selected {
			if !fe.isCover && fe.size() > maxSz {
				maxSz = fe.size()
				maxIdx = j
			}
		}
		if maxIdx == -1 {
			// Unreachable once an oversized cover is dropped up front, since a
			// cover that fits cannot be over the limit on its own. Kept as a
			// guard rather than a panic.
			l.Warn("fitToLimit: nothing left to evict and still over budget, skipping message")
			return nil
		}
		totalBytes -= selected[maxIdx].size()
		selected = append(selected[:maxIdx], selected[maxIdx+1:]...)

		// Refill with the next candidate in shuffled order.
		if nextIdx < len(candidates) {
			selected = append(selected, candidates[nextIdx])
			totalBytes += candidates[nextIdx].size()
			nextIdx++
		}
	}

	// Condition 3: all candidates exhausted without a single image fitting.
	if len(selected) == 0 {
		l.Warn("fitToLimit: no images fit within Discord size limit, skipping message")
		return nil
	}

	return selected
}

// chunkOrdered packs pool into sequential chunks WITHOUT reordering or shuffling.
// A new chunk begins when adding the next file would exceed maxCount files or
// maxBytes total bytes. Input order is always preserved.
//
// A single file larger than maxBytes cannot fit any chunk and is returned in
// oversized instead. Callers that post to a channel are expected to tell the
// reader which files those were: dropping them silently looks identical to the
// album simply not containing them.
func chunkOrdered(l logger.Interface, pool []fileEntry, maxCount, maxBytes int) (chunks [][]fileEntry, oversized []fileEntry) {
	var cur []fileEntry
	curBytes := 0
	for _, fe := range pool {
		if fe.size() > maxBytes {
			l.Warn("chunkOrdered: file %q (%d bytes) exceeds Discord size limit, skipping", fe.name, fe.size())
			oversized = append(oversized, fe)
			continue
		}
		if len(cur) > 0 && (len(cur) >= maxCount || curBytes+fe.size() > maxBytes) {
			chunks = append(chunks, cur)
			cur = nil
			curBytes = 0
		}
		cur = append(cur, fe)
		curBytes += fe.size()
	}
	if len(cur) > 0 {
		chunks = append(chunks, cur)
	}
	return chunks, oversized
}
