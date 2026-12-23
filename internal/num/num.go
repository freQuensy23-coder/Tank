package num

import "github.com/freQuensy23-coder/Tank/internal/pydec"

type Dec = pydec.Dec

func FromAny(v any) (Dec, error)
func FromFloat(f float64) (Dec, error)
func Float(d Dec) float64
func Add(a, b Dec) Dec
func Sub(a, b Dec) Dec
func Mul(a, b Dec) Dec
func Div(a, b Dec) (Dec, error)
func Sum(values []Dec) Dec
func Mean(values []Dec) (Dec, error)
func FloatMean(values []float64) (float64, error)
func Format(d Dec, spec string) (string, error)
func FormatFloat(f float64, spec string) (string, error)
func RoundHalfEven(f float64, digits int) float64
