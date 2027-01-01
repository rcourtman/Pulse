package reporting

import (
	"strings"

	"github.com/go-pdf/fpdf"
)

// ReportCoverBrandName and ReportHeaderBrandName share the existing report
// branding policy with extension renderers. Callers pass already-authorized
// effective branding; these primitives do not grant branding entitlement.
func ReportCoverBrandName(brand *ReportBrand) string { return reportCoverBrandName(brand) }
func ReportHeaderBrandName(brand *ReportBrand, fallback string) string {
	// Callers pass and translate UTF-8. Reports in this package upper-case the
	// name after it has been translated to cp1252.
	if brand != nil && strings.TrimSpace(brand.DisplayName) != "" {
		return strings.ToUpper(strings.TrimSpace(brand.DisplayName))
	}
	return fallback
}

// PDFTextTranslator returns the translator every report uses to print UTF-8
// text with the built-in PDF fonts. It is not safe for concurrent use.
func PDFTextTranslator(pdf *fpdf.Fpdf) func(string) string {
	return cp1252Translator(pdf)
}

// DrawReportBrandLogo uses the same decoding and sizing as existing reports.
func DrawReportBrandLogo(pdf *fpdf.Fpdf, brand *ReportBrand, x, y, width, height float64) {
	NewPDFGenerator().drawBrandLogo(pdf, brand, x, y, width, height)
}
