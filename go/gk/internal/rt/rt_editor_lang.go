package rt

// HighlightQuery holds the language name, full text, and byte range passed to
// a custom editor syntax highlighter.
type HighlightQuery struct {
	Language string
	Text     string
	Range    Range
}

// HighlightRun associates a byte range with a highlight capture or style name.
type HighlightRun struct {
	Range Range
	Name  string
}

// FoldQuery holds the language name and text passed to a custom code-folding callback.
type FoldQuery struct {
	Language string
	Text     string
}

// SyntaxQuery holds the language name, text, and cursor byte offset passed to a
// syntax-context callback.
type SyntaxQuery struct {
	Language string
	Text     string
	Offset   int
}

// LanguageAlias maps an alias (such as a file extension or short name) to a
// canonical language name.
type LanguageAlias struct{ Alias, Name string }

// LineDecorationItem describes a background band and/or gutter icon for one
// zero-based buffer row.
type LineDecorationItem struct {
	Row             int
	Background      Option[Color]
	GutterIcon      string
	GutterIconColor Color
}

// SpacerItem describes blank spacer rows placed above or below a zero-based
// buffer line.
type SpacerItem struct {
	Line       int
	Rows       int
	Above      bool
	Background Option[Color]
}

func init() {
	RegisterShape(ShapeStr, ShapeInfo{"func(cx *Cx, e string)", func(h any, cx *Cx, r *Reader, ret *Tape) bool {
		f, ok := h.(func(*Cx, string))
		if ok {
			f(cx, r.Str())
		}
		return ok
	}})
	RegAsk(func(r *Reader) HighlightQuery { return HighlightQuery{r.Str(), r.Str(), RdRange(r)} },
		func(o *Tape, runs []HighlightRun) {
			o.U32(uint32(len(runs)))
			for _, x := range runs {
				o.U64(uint64(x.Range.Lo))
				o.U64(uint64(x.Range.Hi))
				o.Str(x.Name)
			}
		})
	RegAsk(func(r *Reader) FoldQuery { return FoldQuery{r.Str(), r.Str()} },
		func(o *Tape, folds []FoldRange) {
			o.U32(uint32(len(folds)))
			for _, f := range folds {
				o.U64(uint64(f.StartLine))
				o.U64(uint64(f.EndLine))
			}
		})
	RegAsk(func(r *Reader) SyntaxQuery { return SyntaxQuery{r.Str(), r.Str(), int(r.U64())} },
		func(o *Tape, c SyntaxContext) { o.U16(uint16(c)) })
	RegAsk(func(r *Reader) Range { return RdRange(r) },
		func(o *Tape, items []LineDecorationItem) {
			o.U32(uint32(len(items)))
			for _, d := range items {
				o.U64(uint64(d.Row))
				if bg, ok := d.Background.Get(); ok {
					o.U8(1)
					PutColor(o, bg)
				} else {
					o.U8(0)
				}
				if d.GutterIcon != "" {
					o.U8(1)
					o.Str(d.GutterIcon)
					PutColor(o, d.GutterIconColor)
				} else {
					o.U8(0)
				}
			}
		})
	RegAsk(func(r *Reader) Range { return RdRange(r) },
		func(o *Tape, items []SpacerItem) {
			o.U32(uint32(len(items)))
			for _, s := range items {
				o.U64(uint64(s.Line))
				o.U64(uint64(s.Rows))
				o.Bool(s.Above)
				if bg, ok := s.Background.Get(); ok {
					o.U8(1)
					PutColor(o, bg)
				} else {
					o.U8(0)
				}
			}
		})
	RegAsk(func(r *Reader) string { return r.Str() },
		func(o *Tape, ranges []Range) {
			o.U32(uint32(len(ranges)))
			for _, r := range ranges {
				o.U64(uint64(r.Lo))
				o.U64(uint64(r.Hi))
			}
		})
	RegAsk(func(r *Reader) string { return r.Str() },
		func(o *Tape, words []string) {
			o.U32(uint32(len(words)))
			for _, w := range words {
				o.Str(w)
			}
		})
}

// Highlighter bundles the row-source handle and request channels for a custom
// editor syntax highlighter and optional folder.
type Highlighter struct {
	Src    RowSource
	Styles Ask[HighlightQuery, []HighlightRun]
	Folds  Ask[FoldQuery, []FoldRange]
}

// NewHighlighter registers a custom highlighter for the named languages using
// styles and optional folds callbacks.
func NewHighlighter(cx *Cx, styles func(cx *Cx, q HighlightQuery) []HighlightRun, folds func(cx *Cx, q FoldQuery) []FoldRange,
	languages ...string) Highlighter {
	var h Highlighter
	h.Styles = NewAsk(cx, styles)
	if folds != nil {
		h.Folds = NewAsk(cx, folds)
	}
	h.Src = h.Styles.Src
	o := NewReq(CHighlighterNew)
	o.U64(h.Styles.Src.h)
	o.U64(h.Folds.Src.h)
	o.U32(uint32(len(languages)))
	for _, l := range languages {
		o.Str(l)
	}
	MustCall(*o)
	return h
}

// NewLanguageProvider creates a language provider source with the given aliases
// and optional syntax-context callback.
func NewLanguageProvider(cx *Cx, aliases []LanguageAlias, syntax func(cx *Cx, q SyntaxQuery) SyntaxContext) RowSource {
	var src RowSource
	if syntax != nil {
		src = NewAsk(cx, syntax).Src
	} else {
		src = NewRowSource(cx, 0, func(cx *Cx, at RowAt) Element { return Text("") }, Initial(0), Capacity(16))
	}
	o := NewReq(CLanguagesNew)
	o.U64(src.h)
	o.Bool(syntax != nil)
	o.U32(uint32(len(aliases)))
	for _, a := range aliases {
		o.Str(a.Alias)
		o.Str(a.Name)
	}
	MustCall(*o)
	return src
}

// NewLineDecorations registers a line decoration provider backed by f. Set
// hasGutterIcons to reserve a gutter icon column and paint gutter icons.
func NewLineDecorations(cx *Cx, f func(cx *Cx, rows Range) []LineDecorationItem, hasGutterIcons bool) RowSource {
	ask := NewAsk(cx, f)
	o := NewReq(CLineDecorationsNew)
	o.U64(ask.Src.h)
	o.Bool(hasGutterIcons)
	MustCall(*o)
	return ask.Src
}

// NewSpacerProvider registers a spacer provider backed by f.
func NewSpacerProvider(cx *Cx, f func(cx *Cx, lines Range) []SpacerItem) RowSource {
	ask := NewAsk(cx, f)
	o := NewReq(CSpacerProviderNew)
	o.U64(ask.Src.h)
	MustCall(*o)
	return ask.Src
}

// NewSpellChecker registers a spell checker backed by misspelled, optional
// guesses, and optional learn callbacks.
func NewSpellChecker(cx *Cx, misspelled func(cx *Cx, text string) []Range, guesses func(cx *Cx, word string) []string, learn func(cx *Cx, word string)) RowSource {
	m := NewAsk(cx, misspelled)
	var gSrc uint64
	if guesses != nil {
		gSrc = NewAsk(cx, guesses).Src.h
	}
	o := NewReq(CSpellCheckerNew)
	o.U64(m.Src.h)
	o.U64(gSrc)
	if learn != nil {
		slot, gen := KeepHandler(cx, learn, ShapeStr)
		o.U8(1)
		o.U32(slot)
		o.U32(gen)
	} else {
		o.U8(0)
	}
	MustCall(*o)
	return m.Src
}
