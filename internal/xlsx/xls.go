package xlsx

import (
	"fmt"
	"strconv"
	"strings"

	xls "github.com/shakinm/xlsReader/xls"
)

// openXLS reads an Excel 97-2003 workbook (BIFF8) and converts it into the same
// in-memory structure as the .xlsx reader, so the importer does not care about
// the file format.
//
// Note: the underlying library ignores FORMULA records, so cells whose value is
// computed by a formula (typically the total rows of the ledger) come back
// empty. The importer reconstructs those totals from the detail rows.
func openXLS(path string) (f *File, err error) {
	defer func() {
		if r := recover(); r != nil {
			f, err = nil, fmt.Errorf("không đọc được tệp .xls %s: %v", path, r)
		}
	}()

	wb, err := xls.OpenFile(path)
	if err != nil {
		return nil, err
	}
	names := wb.GetSheets()
	out := &File{byName: map[string]*Sheet{}}
	for i := 0; i < len(names); i++ {
		sh, err := wb.GetSheet(i)
		if err != nil || sh == nil {
			continue
		}
		sheet := &Sheet{Name: normalizeLegacyText(sh.GetName()), Rows: map[int]map[int]Cell{}}
		rows := sh.GetNumberRows()
		for r := 0; r < rows; r++ {
			row, err := sh.GetRow(r)
			if err != nil || row == nil {
				continue
			}
			cols := row.GetCols()
			for c := 0; c < len(cols); c++ {
				cell, ok := convertXLSCell(cols[c])
				if !ok {
					continue
				}
				rowNum, colNum := r+1, c+1
				if sheet.Rows[rowNum] == nil {
					sheet.Rows[rowNum] = map[int]Cell{}
				}
				sheet.Rows[rowNum][colNum] = cell
				if rowNum > sheet.MaxRow {
					sheet.MaxRow = rowNum
				}
				if colNum > sheet.MaxCol {
					sheet.MaxCol = colNum
				}
			}
		}
		out.Sheets = append(out.Sheets, sheet)
		out.byName[sheet.Name] = sheet
		out.byName[strings.ToLower(sheet.Name)] = sheet
	}
	if len(out.Sheets) == 0 {
		return nil, fmt.Errorf("tệp .xls không có sheet nào đọc được")
	}
	return out, nil
}

// cellLike is the subset of structure.CellData we rely on.
type cellLike interface {
	GetType() string
	GetString() string
	GetFloat64() float64
}

func convertXLSCell(cd cellLike) (Cell, bool) {
	if cd == nil {
		return Cell{}, false
	}
	kind := strings.ToLower(cd.GetType())
	text := normalizeLegacyText(strings.TrimSpace(cd.GetString()))
	if text == "" && !isXLSNumeric(kind) {
		return Cell{}, false
	}
	cell := Cell{Text: text}
	if isXLSNumeric(kind) {
		// numeric cell: prefer the exact text (it carries the full precision)
		if f, err := strconv.ParseFloat(strings.ReplaceAll(text, ",", ""), 64); err == nil {
			cell.Num, cell.IsNum = f, true
		} else if num := cd.GetFloat64(); num != 0 || text != "" {
			cell.Num, cell.IsNum = num, true
		}
		if cell.Text == "" && cell.IsNum {
			cell.Text = strconv.FormatFloat(cell.Num, 'f', -1, 64)
		}
	}
	return cell, true
}

// isXLSNumeric reports whether a cell type holds a number.
func isXLSNumeric(kind string) bool {
	switch {
	case strings.Contains(kind, "label"), strings.Contains(kind, "sst"),
		strings.Contains(kind, "string"), strings.Contains(kind, "bool"):
		return false
	}
	return strings.Contains(kind, "rk") || strings.Contains(kind, "number") ||
		strings.Contains(kind, "formula") || strings.Contains(kind, "decimal") ||
		strings.Contains(kind, "int")
}
