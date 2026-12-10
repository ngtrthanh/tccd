// Package xlsx is a minimal, dependency-free reader for .xlsx workbooks.
// It supports shared strings, inline strings, numeric cells and named sheets,
// which is all that is needed to read the trade-union monthly ledgers.
package xlsx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Cell is a single spreadsheet cell.
type Cell struct {
	Text  string
	Num   float64
	IsNum bool
}

// Sheet is a decoded worksheet. Rows and columns are 1-based.
type Sheet struct {
	Name   string
	Rows   map[int]map[int]Cell
	MaxRow int
	MaxCol int
}

// Text returns the textual value of a cell ("" when empty).
func (s *Sheet) Text(r, c int) string {
	if row, ok := s.Rows[r]; ok {
		return strings.TrimSpace(row[c].Text)
	}
	return ""
}

// Float returns the numeric value of a cell.
func (s *Sheet) Float(r, c int) (float64, bool) {
	if row, ok := s.Rows[r]; ok {
		if cell, ok := row[c]; ok && cell.IsNum {
			return cell.Num, true
		}
	}
	return 0, false
}

// File is a decoded workbook.
type File struct {
	Sheets []*Sheet
	byName map[string]*Sheet
}

// Sheet returns a worksheet by name (case-insensitive) or nil.
func (f *File) Sheet(name string) *Sheet {
	if s, ok := f.byName[name]; ok {
		return s
	}
	return f.byName[strings.ToLower(strings.TrimSpace(name))]
}

// SheetNames lists worksheets in workbook order.
func (f *File) SheetNames() []string {
	out := make([]string, 0, len(f.Sheets))
	for _, s := range f.Sheets {
		out = append(out, s.Name)
	}
	return out
}

type sheetRef struct {
	name string
	rid  string
}

// Open reads an Excel workbook: .xlsx/.xlsm (zip + XML) or .xls (BIFF8).
func Open(path string) (*File, error) {
	if IsXLSPath(path) {
		return openXLS(path)
	}
	return openXLSX(path)
}

// IsXLSPath reports whether the path points at a legacy Excel 97-2003 file.
func IsXLSPath(path string) bool {
	switch strings.ToLower(pathExt(path)) {
	case ".xls", ".xlt":
		return true
	}
	return false
}

// SupportedExt reports whether Open can read the extension.
func SupportedExt(path string) bool {
	switch strings.ToLower(pathExt(path)) {
	case ".xlsx", ".xlsm", ".xls", ".xlt":
		return true
	}
	return false
}

func pathExt(path string) string {
	if i := strings.LastIndexAny(path, `.\/`); i >= 0 && path[i] == '.' {
		return path[i:]
	}
	return ""
}

// openXLSX reads an .xlsx (Office Open XML) workbook.
func openXLSX(path string) (*File, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer zr.Close()

	files := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		files[strings.ToLower(strings.TrimPrefix(f.Name, "/"))] = f
	}
	read := func(name string) ([]byte, error) {
		f, ok := files[strings.ToLower(name)]
		if !ok {
			return nil, fmt.Errorf("xlsx: missing part %q", name)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return io.ReadAll(rc)
	}

	var shared []string
	if data, err := read("xl/sharedStrings.xml"); err == nil {
		shared = parseSharedStrings(data)
	}

	wbData, err := read("xl/workbook.xml")
	if err != nil {
		return nil, err
	}
	refs := parseWorkbook(wbData)

	targets := map[string]string{}
	if data, err := read("xl/_rels/workbook.xml.rels"); err == nil {
		targets = parseRels(data)
	}

	out := &File{byName: map[string]*Sheet{}}
	for i, ref := range refs {
		path := targets[ref.rid]
		if path == "" {
			path = fmt.Sprintf("worksheets/sheet%d.xml", i+1)
		}
		path = strings.TrimPrefix(path, "/")
		if !strings.HasPrefix(path, "xl/") {
			path = "xl/" + path
		}
		data, err := read(path)
		if err != nil {
			return nil, fmt.Errorf("xlsx: sheet %q: %w", ref.name, err)
		}
		sh, err := parseSheet(ref.name, data, shared)
		if err != nil {
			return nil, fmt.Errorf("xlsx: sheet %q: %w", ref.name, err)
		}
		out.Sheets = append(out.Sheets, sh)
		out.byName[sh.Name] = sh
		out.byName[strings.ToLower(sh.Name)] = sh
	}
	return out, nil
}

func parseSharedStrings(data []byte) []string {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var out []string
	var buf strings.Builder
	inSI, inT := false, false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				buf.Reset()
			case "t":
				inT = true
			}
		case xml.CharData:
			if inSI && inT {
				buf.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inT = false
			case "si":
				inSI = false
				out = append(out, buf.String())
			}
		}
	}
	return out
}

func parseWorkbook(data []byte) []sheetRef {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var out []sheetRef
	var cur sheetRef
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "sheet" {
				cur = sheetRef{}
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "name":
						cur.name = a.Value
					case "id":
						if strings.Contains(a.Name.Space, "relationships") {
							cur.rid = a.Value
						}
					}
				}
			}
		case xml.EndElement:
			if t.Name.Local == "sheet" && cur.name != "" {
				out = append(out, cur)
				cur = sheetRef{}
			}
		}
	}
	return out
}

func parseRels(data []byte) map[string]string {
	dec := xml.NewDecoder(bytes.NewReader(data))
	out := map[string]string{}
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "Relationship" {
			continue
		}
		var id, target string
		for _, a := range start.Attr {
			switch a.Name.Local {
			case "Id":
				id = a.Value
			case "Target":
				target = a.Value
			}
		}
		if id != "" && target != "" {
			out[id] = target
		}
	}
	return out
}

func parseSheet(name string, data []byte, shared []string) (*Sheet, error) {
	sh := &Sheet{Name: name, Rows: map[int]map[int]Cell{}}
	dec := xml.NewDecoder(bytes.NewReader(data))

	var (
		rowSeq, curRow, curCol, maxCol int
		cellType                       string
		vBuf, tBuf                     strings.Builder
		inV, inT, haveCell             bool
	)

	store := func() {
		if !haveCell {
			return
		}
		cell := Cell{}
		v := vBuf.String()
		switch cellType {
		case "s":
			if idx, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && idx >= 0 && idx < len(shared) {
				cell.Text = shared[idx]
			}
		case "inlineStr":
			cell.Text = tBuf.String()
		case "b":
			cell.Text = v
		default:
			if v != "" {
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					cell.Num, cell.IsNum = f, true
					cell.Text = v
				} else {
					cell.Text = v
				}
			}
			if tBuf.Len() > 0 && cell.Text == "" {
				cell.Text = tBuf.String()
			}
		}
		if cell.Text == "" && !cell.IsNum && tBuf.Len() > 0 {
			cell.Text = tBuf.String()
		}
		if curRow < 1 || curCol < 1 {
			return
		}
		row := sh.Rows[curRow]
		if row == nil {
			row = map[int]Cell{}
			sh.Rows[curRow] = row
		}
		row[curCol] = cell
		if curRow > sh.MaxRow {
			sh.MaxRow = curRow
		}
		if curCol > maxCol {
			maxCol = curCol
		}
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				rowSeq++
				curRow = rowSeq
				for _, a := range t.Attr {
					if a.Name.Local == "r" {
						if n, err := strconv.Atoi(a.Value); err == nil {
							curRow = n
						}
					}
				}
			case "c":
				haveCell, cellType, curCol = true, "", 0
				vBuf.Reset()
				tBuf.Reset()
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "t":
						cellType = a.Value
					case "r":
						curCol = colIndex(a.Value)
					}
				}
			case "v":
				inV = true
				vBuf.Reset()
			case "t":
				inT = true
			}
		case xml.CharData:
			switch {
			case inV:
				vBuf.Write(t)
			case inT:
				tBuf.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				inV = false
			case "t":
				inT = false
			case "c":
				store()
				haveCell = false
			}
		}
	}
	sh.MaxCol = maxCol
	return sh, nil
}

func colIndex(ref string) int {
	n := 0
	for _, r := range ref {
		if r >= 'A' && r <= 'Z' {
			n = n*26 + int(r-'A') + 1
		} else if r >= 'a' && r <= 'z' {
			n = n*26 + int(r-'a') + 1
		} else {
			break
		}
	}
	return n
}

// SerialToDate converts an Excel serial date (1900 system) to a time.Time.
func SerialToDate(serial float64) time.Time {
	base := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	return base.AddDate(0, 0, int(serial))
}

// SortedRowNumbers returns the populated row numbers in ascending order.
func (s *Sheet) SortedRowNumbers() []int {
	out := make([]int, 0, len(s.Rows))
	for r := range s.Rows {
		out = append(out, r)
	}
	sort.Ints(out)
	return out
}
