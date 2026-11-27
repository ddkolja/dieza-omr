package ml

// Классы модели (classes.py CLASSES).
const (
	ClassBG = iota
	ClassStaff
	ClassLedger
	ClassHeadBlack
	ClassHeadHalf
	ClassHeadWhole
	ClassStem
	ClassBeam
	ClassFlag
	ClassSharp
	ClassFlat
	ClassNatural
	ClassRestLong
	ClassRestQuarter
	ClassRestShort
	ClassClefG
	ClassClefF
	ClassBarline
	ClassDot
	ClassKeySharp
	ClassKeyFlat
	ClassTimesig
	ClassText
	ClassOther
	NClasses = 24
)

// ClassNames maps class index to name.
var ClassNames = []string{
	"BG", "Staff", "Ledger", "HeadBlack", "HeadHalf", "HeadWhole",
	"Stem", "Beam", "Flag", "Sharp", "Flat", "Natural",
	"RestLong", "RestQuarter", "RestShort", "ClefG", "ClefF",
	"Barline", "Dot", "KeySharp", "KeyFlat", "Timesig", "Text", "Other",
}

// TargetIL — TARGET_IL из infer.py.
const TargetIL = 20.0
