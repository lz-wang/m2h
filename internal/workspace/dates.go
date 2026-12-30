package workspace

import "time"

type RecentDocument struct {
	Path       string `json:"path"`
	Title      string `json:"title"`
	Date       string `json:"date"`
	DateSource string `json:"dateSource"`
}

func Dated(virtual, title, date string, modified time.Time) RecentDocument {
	source := "frontmatter"
	if date == "" {
		date = modified.Format(time.DateOnly)
		source = "mtime"
	}
	return RecentDocument{Path: virtual, Title: title, Date: date, DateSource: source}
}
