package domain

import "testing"

func TestReadingPriority(t *testing.T) {
	for _, tt := range []struct {
		relevance, value, want RelevanceScore
	}{
		{60, 90, 81}, {90, 60, 69}, {60, 10, 25}, {100, 0, 30},
		{0, 100, 70}, {0, 0, 0}, {100, 100, 100}, {60, 85, 78},
		{-10, 100, 70}, {100, 200, 100},
	} {
		if got := ReadingPriority(tt.relevance, tt.value); got != tt.want {
			t.Errorf("priority(%d, %d) = %d, want %d", tt.relevance, tt.value, got, tt.want)
		}
	}
}
