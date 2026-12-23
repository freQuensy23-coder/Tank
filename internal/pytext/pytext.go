package pytext

func Repr(v any) string
func Strip(s string) string
func StripChars(s, chars string) string
func RStrip(s string) string
func LStrip(s string) string
func Fields(s string) []string
func CollapseSpace(s string) string
func SplitLines(s string) []string
func Capitalize(s string) string
func Lower(s string) string
func Upper(s string) string
func CaseFold(s string) string
func Len(s string) int
func Slice(s string, start, end int) string
func IsSpace(r rune) bool
func IsWord(r rune) bool
func IsWordBoundary(s string, byteIndex int) bool
func EscapeHTML(s string) string
func UnescapeHTML(s string) string
func UTF16Len(s string) int
func UTF16Prefix(s string, units int) string
func ClipUTF16(s string, units int) string

type Opcode struct {
	Tag            string
	I1, I2, J1, J2 int
}

func Ratio(a, b string) float64
func Opcodes(a, b []string) []Opcode
func UnifiedDiff(a, b []string, fromFile, toFile string, context int) []string
