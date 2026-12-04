package jpx

import (
	"archive/zip"
	"bytes"
	"os"
	"testing"
)

func TestParseRejectsMissingColumnsAndEmptyData(t *testing.T) {
	for _, row := range []string{
		`<c r="A1" t="inlineStr"><is><t>コード</t></is></c>`,
		`<c r="A1" t="inlineStr"><is><t>コード</t></is></c>
		 <c r="B1" t="inlineStr"><is><t>銘柄名</t></is></c>
		 <c r="C1" t="inlineStr"><is><t>市場・商品区分</t></is></c>
		 <c r="D1" t="inlineStr"><is><t>33業種区分</t></is></c>`,
	} {
		var data bytes.Buffer
		workbook := zip.NewWriter(&data)
		sheet, err := workbook.Create("xl/worksheets/sheet1.xml")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sheet.Write([]byte("<worksheet><sheetData><row>" + row + "</row></sheetData></worksheet>")); err != nil {
			t.Fatal(err)
		}
		if err := workbook.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := Parse(data.Bytes()); err == nil {
			t.Fatalf("accepted incomplete listing file: %s", row)
		}
	}
}

// KABU_JPX_SAMPLE points at a downloaded data_j.xlsx for a manual check.
func TestParseDownloadedWorkbook(t *testing.T) {
	path := os.Getenv("KABU_JPX_SAMPLE")
	if path == "" {
		t.Skip("KABU_JPX_SAMPLE not set")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	byCode := map[string]string{}
	common := 0
	for _, r := range rows {
		byCode[r.Code] = r.Name + "|" + r.Segment + "|" + r.Sector
		if r.Common {
			common++
		}
	}
	t.Logf("rows=%d common=%d 7203=%s 6758=%s 9432=%s", len(rows), common, byCode["7203"], byCode["6758"], byCode["9432"])
	if byCode["7203"] != "トヨタ自動車|プライム|輸送用機器" {
		t.Fatalf("7203 = %q", byCode["7203"])
	}
}
