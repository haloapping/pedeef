package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// parseRanges reads a page selection such as "1-3, 5, 8-10". Ranges are
// one-based, inclusive, and may not overlap: each output is one range.
func parseRanges(input string, pages int) ([]PageRange, error) {
	if pages <= 0 {
		return nil, fmt.Errorf("this PDF has no pages")
	}
	runes := []rune(strings.TrimSpace(input))
	if len(runes) == 0 {
		return nil, fmt.Errorf("enter page ranges, for example 1-3, 5, 8-10")
	}
	for i, r := range runes {
		switch r {
		case '–', '—', '‒', '−':
			runes[i] = '-'
		}
	}
	var ranges []PageRange
	for i := 0; i < len(runes); {
		for i < len(runes) && isSpace(runes[i]) {
			i++
		}
		if i >= len(runes) {
			break
		}
		start, next, ok := readRangeNumber(runes, i)
		if !ok {
			return nil, fmt.Errorf("couldn't read a page number near %q", excerpt(runes[i:]))
		}
		i = next
		for i < len(runes) && isSpace(runes[i]) {
			i++
		}
		end := start
		if i < len(runes) && runes[i] == '-' {
			i++
			for i < len(runes) && isSpace(runes[i]) {
				i++
			}
			var endOK bool
			end, next, endOK = readRangeNumber(runes, i)
			if !endOK {
				return nil, fmt.Errorf("a dash needs a page number after it")
			}
			i = next
			for i < len(runes) && isSpace(runes[i]) {
				i++
			}
		}
		if start < 1 || end < 1 {
			return nil, fmt.Errorf("page numbers start at 1")
		}
		if end < start {
			return nil, fmt.Errorf("range %d-%d ends before it starts", start, end)
		}
		if start > pages || end > pages {
			return nil, fmt.Errorf("this PDF has %s; page %d is out of range", plural(pages, "page", "pages"), max(start, end))
		}
		ranges = append(ranges, PageRange{From: start, To: end})
		if len(ranges) > 100_000 {
			return nil, fmt.Errorf("too many page ranges")
		}
		if i < len(runes) && runes[i] != ',' {
			return nil, fmt.Errorf("separate ranges with commas")
		}
		if i < len(runes) {
			i++
			if i == len(runes) {
				return nil, fmt.Errorf("there is an extra comma at the end")
			}
		}
	}
	if len(ranges) == 0 {
		return nil, fmt.Errorf("enter page ranges, for example 1-3, 5, 8-10")
	}
	ordered := append([]PageRange(nil), ranges...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].From < ordered[j].From })
	for i := 1; i < len(ordered); i++ {
		if ordered[i].From <= ordered[i-1].To {
			return nil, fmt.Errorf("ranges %s and %s overlap", formatRange(ordered[i-1]), formatRange(ordered[i]))
		}
	}
	return ranges, nil
}

func readRangeNumber(runes []rune, at int) (int, int, bool) {
	if at >= len(runes) || runes[at] < '0' || runes[at] > '9' {
		return 0, at, false
	}
	end := at
	for end < len(runes) && runes[end] >= '0' && runes[end] <= '9' {
		end++
	}
	n, err := strconv.Atoi(string(runes[at:end]))
	if err != nil || n > 1_000_000 {
		return 0, at, false
	}
	return n, end, true
}

func isSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r'
}

func excerpt(runes []rune) string {
	if len(runes) > 12 {
		runes = runes[:12]
	}
	return string(runes)
}

func formatRange(r PageRange) string {
	if r.From == r.To {
		return fmt.Sprintf("page %d", r.From)
	}
	return fmt.Sprintf("pages %d-%d", r.From, r.To)
}

func rangesPageCount(ranges []PageRange) int {
	total := 0
	for _, r := range ranges {
		total += r.Len()
	}
	return total
}

func rangesSummary(ranges []PageRange) string {
	return fmt.Sprintf("%s · %s", plural(len(ranges), "PDF", "PDFs"), plural(rangesPageCount(ranges), "page", "pages"))
}

func plural(n int, singular, many string) string {
	if n == 1 {
		return "1 " + singular
	}
	return fmt.Sprintf("%d %s", n, many)
}

func formatBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	value := float64(n)
	for _, unit := range units {
		value /= 1024
		if value < 1024 || unit == units[len(units)-1] {
			if value >= 100 {
				return fmt.Sprintf("%.0f %s", value, unit)
			}
			if value >= 10 {
				return fmt.Sprintf("%.1f %s", value, unit)
			}
			return fmt.Sprintf("%.1f %s", value, unit)
		}
	}
	return fmt.Sprintf("%d B", n)
}
