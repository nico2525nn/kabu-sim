// Package jpx reads the exchange's listed-company file (data_j.xlsx) without
// a spreadsheet dependency: the workbook is a zip of shared strings and one
// worksheet.
package jpx

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"kabu-sim/internal/adapters/storage"
)

// DefaultURL is the JPX "東証上場銘柄一覧" workbook.
const DefaultURL = "https://www.jpx.co.jp/markets/statistics-equities/misc/tvdivq0000001vg2-att/data_j.xlsx"

const maxWorkbook = 16 << 20

// Fetch downloads and parses the workbook.
func Fetch(ctx context.Context, client *http.Client, url string) ([]storage.JPListing, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "kabu-sim")
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("jpx listing: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxWorkbook+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxWorkbook {
		return nil, errors.New("jpx listing: workbook too large")
	}
	return Parse(body)
}

type cell struct {
	Ref   string `xml:"r,attr"`
	Type  string `xml:"t,attr"`
	Value string `xml:"v"`
	Text  string `xml:"is>t"`
}

type row struct {
	Cells []cell `xml:"c"`
}

// Parse reads code, name, market segment and 33-sector columns by their
// Japanese headers, so column order changes do not shift meanings.
func Parse(data []byte) ([]storage.JPListing, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("jpx listing: %w", err)
	}
	files := map[string]*zip.File{}
	for _, f := range z.File {
		files[f.Name] = f
	}
	shared, err := sharedStrings(files["xl/sharedStrings.xml"])
	if err != nil {
		return nil, err
	}
	sheet := files["xl/worksheets/sheet1.xml"]
	if sheet == nil {
		return nil, errors.New("jpx listing: worksheet missing")
	}
	rc, err := sheet.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	dec := xml.NewDecoder(io.LimitReader(rc, 64<<20))
	columns := map[string]int{}
	var out []storage.JPListing
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("jpx listing: %w", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "row" {
			continue
		}
		var r row
		if err := dec.DecodeElement(&r, &start); err != nil {
			return nil, fmt.Errorf("jpx listing: %w", err)
		}
		values := map[int]string{}
		for _, c := range r.Cells {
			v := c.Value
			switch c.Type {
			case "s":
				i, err := strconv.Atoi(v)
				if err != nil || i < 0 || i >= len(shared) {
					continue
				}
				v = shared[i]
			case "inlineStr":
				v = c.Text
			}
			values[column(c.Ref)] = strings.TrimSpace(v)
		}
		if len(columns) == 0 {
			for i, v := range values {
				columns[v] = i
			}
			if _, ok := columns["コード"]; !ok {
				columns = map[string]int{}
				continue
			}
			for _, header := range []string{"銘柄名", "市場・商品区分", "33業種区分"} {
				if _, ok := columns[header]; !ok {
					return nil, fmt.Errorf("jpx listing: required column %q missing", header)
				}
			}
			continue
		}
		code := strings.TrimSuffix(values[columns["コード"]], ".0")
		segment := values[columns["市場・商品区分"]]
		sector := values[columns["33業種区分"]]
		if sector == "-" {
			sector = ""
		}
		l := storage.JPListing{Code: code, Name: values[columns["銘柄名"]], Sector: sector,
			Segment: strings.TrimSuffix(strings.TrimSuffix(segment, "（内国株式）"), "（外国株式）"),
			Common:  strings.HasSuffix(segment, "（内国株式）")}
		if l.Code != "" && l.Name != "" {
			out = append(out, l)
		}
	}
	if len(columns) == 0 {
		return nil, errors.New("jpx listing: header row missing")
	}
	if len(out) == 0 {
		return nil, errors.New("jpx listing: no listing data")
	}
	return out, nil
}

func sharedStrings(f *zip.File) ([]string, error) {
	if f == nil {
		return nil, nil
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	var doc struct {
		Items []struct {
			Text string `xml:"t"`
			Runs []struct {
				Text string `xml:"t"`
			} `xml:"r"`
		} `xml:"si"`
	}
	if err := xml.NewDecoder(io.LimitReader(rc, 64<<20)).Decode(&doc); err != nil {
		return nil, fmt.Errorf("jpx listing: %w", err)
	}
	out := make([]string, len(doc.Items))
	for i, it := range doc.Items {
		if it.Text != "" || len(it.Runs) == 0 {
			out[i] = it.Text
			continue
		}
		var b strings.Builder
		for _, r := range it.Runs {
			b.WriteString(r.Text)
		}
		out[i] = b.String()
	}
	return out, nil
}

// column converts a cell reference such as "C12" to a zero-based column.
func column(ref string) int {
	n := 0
	for _, r := range ref {
		if r < 'A' || r > 'Z' {
			break
		}
		n = n*26 + int(r-'A'+1)
	}
	return n - 1
}
