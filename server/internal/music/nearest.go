package music

import (
	"context"
	"fmt"
	"strings"
	"unicode"
)

// Nearest is what was probably meant by a search that finds nothing: each word
// the music does not know becomes the closest one it knows. It is empty when a
// word has none.
func (r Reader) Nearest(ctx context.Context, search string) (string, error) {
	rows, err := r.DB.Query(ctx, `SELECT w, count(*)::integer FROM music_tracks t, unnest(string_to_array(t.search, ' ')) w
 WHERE t.playable AND t.library_id = ANY($1) GROUP BY w`, r.Libraries)
	if err != nil {
		return "", fmt.Errorf("read the words of the music: %w", err)
	}
	defer rows.Close()
	known := map[string]int{}
	for rows.Next() {
		var w string
		var n int
		if err := rows.Scan(&w, &n); err != nil {
			return "", fmt.Errorf("read the words of the music: %w", err)
		}
		known[strings.TrimFunc(w, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })] += n
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("read the words of the music: %w", err)
	}
	return nearest(search, known), nil
}

// nearest puts the closest known word in the place of every unknown one; known
// has how often each word is there.
func nearest(search string, known map[string]int) string {
	words := strings.Fields(Fold(search))
	for i, word := range words {
		typed := []rune(word)
		// A short word is close to too many others.
		most := min(len(typed)/4, 2)
		best, bestAway := "", most+1
		for w, n := range known {
			if strings.Contains(w, word) {
				best = word
				break
			}
			if away := typos(typed, []rune(w), most); away < bestAway || away == bestAway && away <= most && (n > known[best] || n == known[best] && w < best) {
				best, bestAway = w, away
			}
		}
		if best == "" {
			return ""
		}
		words[i] = best
	}
	return strings.Join(words, " ")
}

// typos is how many letters are wrong, missing, too many or swapped between
// what was typed and a word or its beginning, for a word still being typed.
// Above most it is only more than most.
func typos(typed, word []rune, most int) int {
	if len(word) < len(typed)-most {
		return most + 1
	}
	word = word[:min(len(word), len(typed)+most)]
	var before, last []int
	row := make([]int, len(word)+1)
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(typed); i++ {
		before, last, row = last, row, make([]int, len(word)+1)
		row[0] = i
		for j := 1; j <= len(word); j++ {
			row[j] = min(last[j], row[j-1]) + 1
			if typed[i-1] == word[j-1] {
				row[j] = min(row[j], last[j-1])
			} else {
				row[j] = min(row[j], last[j-1]+1)
			}
			if i > 1 && j > 1 && typed[i-1] == word[j-2] && typed[i-2] == word[j-1] {
				row[j] = min(row[j], before[j-2]+1)
			}
		}
	}
	away := row[len(word)]
	for _, n := range row {
		away = min(away, n)
	}
	return away
}
