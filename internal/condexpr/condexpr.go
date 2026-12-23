package condexpr

type Requirement struct {
	Metric string
	Window string
}

type Leaf struct {
	Metric  string
	Window  string
	Op      string
	Value   any
	Persist int
}

type Expr struct {
	Raw    any
	All    []Leaf
	Timed  bool
	DueAt  string
	Reason string
}

func Parse(raw any) (Expr, error)
func (e Expr) Requirements() []Requirement
func Compare(actual any, op string, target any) (bool, error)
func SupportedMetrics() []string
func Categorical(metric string) bool
