package reporting

import (
	"reflect"
	"strings"
	"unicode"

	"github.com/go-pdf/fpdf"
	"golang.org/x/text/unicode/norm"
)

// The PDF renderer uses fpdf core fonts (Arial), which read text as cp1252
// bytes. Free-form strings entering ReportData/MultiReportData are UTF-8:
// AI narrative prose full of em dashes and curly quotes, user-controlled
// resource names, alert messages, brand display names. Writing them
// untranslated renders mojibake in the PDF (an em dash becomes "â€”").
//
// translateReportStrings and translateMultiReportStrings rewrite every
// reachable string field through fpdf's cp1252 translator once, before
// rendering, so individual write sites never have to think about encoding.
// Reflection (rather than a hand-maintained field list) keeps newly added
// narrative, branding, and enrichment fields covered without anyone having
// to remember this layer exists. Runes cp1252 cannot represent become their
// nearest plain spelling ("Łódź" prints as "Lódz", "≥" as ">="). Only scripts
// with no Latin spelling, such as Cyrillic, degrade to "." (fpdf's documented
// behaviour).
//
// The translator must be created per Generate call: fpdf's translator
// closure reuses an internal buffer, so it is not safe for concurrent use,
// and one PDFGenerator is shared across concurrent requests. Translation
// mutates the data in place; report data is built per request, so no caller
// observes the rewrite.

// plainSpellings covers letters that Unicode does not decompose, and the
// punctuation and symbols that AI prose uses most.
var plainSpellings = map[rune]string{
	'ł': "l", 'Ł': "L", 'đ': "d", 'Đ': "D", 'ħ': "h", 'Ħ': "H", 'ı': "i", 'ŧ': "t", 'Ŧ': "T",
	'\u2010': "-", '\u2011': "-", '\u2012': "-", '\u2015': "—", '\u2212': "-",
	'\u2009': " ", '\u202f': " ", '\u200b': "", '\u2060': "", '\ufe0f': "", '\ufeff': "",
	'→': "->", '←': "<-", '↔': "<->", '≥': ">=", '≤': "<=", '≠': "!=", '≈': "~", '✓': "OK", '✔': "OK",
}

// cp1252Translator returns fpdf's cp1252 translator with plain spellings for
// the characters cp1252 lacks.
func cp1252Translator(pdf *fpdf.Fpdf) func(string) string {
	tr := pdf.UnicodeTranslatorFromDescriptor("")
	return func(text string) string {
		var out strings.Builder
		for _, r := range norm.NFC.String(text) {
			encoded := tr(string(r))
			if r == '.' || encoded != "." {
				out.WriteString(encoded)
				continue
			}
			if spelling, ok := plainSpellings[r]; ok {
				out.WriteString(tr(spelling))
				continue
			}
			// A letter with an accent cp1252 lacks prints without the accent.
			base := []rune(norm.NFD.String(string(r)))[0]
			if base != r {
				out.WriteString(tr(string(base)))
			} else if !unicode.Is(unicode.Mn, r) {
				out.WriteString(encoded)
			}
		}
		return out.String()
	}
}

// upperCP1252 upper-cases text that is already in cp1252. strings.ToUpper reads
// it as UTF-8 and turns every accented letter into a replacement character.
func upperCP1252(text string) string {
	upper := []byte(text)
	for i, c := range upper {
		switch {
		case c >= 'a' && c <= 'z', c >= 0xe0 && c <= 0xfe && c != 0xf7:
			upper[i] = c - 0x20
		case c == 0x9a, c == 0x9c, c == 0x9e:
			upper[i] = c - 0x10
		case c == 0xff:
			upper[i] = 0x9f
		}
	}
	return string(upper)
}

// translateReportStrings rewrites every string field reachable from data
// into the cp1252 byte space the core PDF fonts expect. tr is the output of
// pdf.UnicodeTranslatorFromDescriptor for the document being generated.
func translateReportStrings(data *ReportData, tr func(string) string) {
	if data == nil || tr == nil {
		return
	}
	translateStringFields(reflect.ValueOf(data).Elem(), tr, map[uintptr]bool{})
}

// translateMultiReportStrings is the fleet-report counterpart of
// translateReportStrings, covering the fleet narrative and every
// per-resource ReportData.
func translateMultiReportStrings(data *MultiReportData, tr func(string) string) {
	if data == nil || tr == nil {
		return
	}
	translateStringFields(reflect.ValueOf(data).Elem(), tr, map[uintptr]bool{})
}

// translateStringFields walks v depth-first and rewrites every settable
// string through tr. visited guards pointer aliasing (e.g. a *ReportBrand
// shared between MultiReportData and its per-resource ReportData entries):
// cp1252 translation is not idempotent, because a second pass would read
// the raw high bytes as invalid UTF-8 and flatten them to ".".
func translateStringFields(v reflect.Value, tr func(string) string, visited map[uintptr]bool) {
	switch v.Kind() {
	case reflect.String:
		if v.CanSet() {
			v.SetString(tr(v.String()))
		}
	case reflect.Pointer:
		if v.IsNil() || visited[v.Pointer()] {
			return
		}
		visited[v.Pointer()] = true
		translateStringFields(v.Elem(), tr, visited)
	case reflect.Struct:
		t := v.Type()
		for i := 0; i < v.NumField(); i++ {
			// Unexported fields (time.Time internals) are read-only
			// through reflection and hold nothing user-visible.
			if !t.Field(i).IsExported() {
				continue
			}
			translateStringFields(v.Field(i), tr, visited)
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			translateStringFields(v.Index(i), tr, visited)
		}
	case reflect.Map:
		// Keys stay untouched: they are lookup identifiers (metric
		// names), and translating them would break renderer lookups.
		for _, k := range v.MapKeys() {
			mv := v.MapIndex(k)
			switch mv.Kind() {
			case reflect.String:
				v.SetMapIndex(k, reflect.ValueOf(tr(mv.String())).Convert(mv.Type()))
			case reflect.Struct:
				// Map values are not addressable; translate a
				// copy and store it back.
				cp := reflect.New(mv.Type()).Elem()
				cp.Set(mv)
				translateStringFields(cp, tr, visited)
				v.SetMapIndex(k, cp)
			case reflect.Pointer, reflect.Slice, reflect.Map:
				translateStringFields(mv, tr, visited)
			}
		}
	}
}
