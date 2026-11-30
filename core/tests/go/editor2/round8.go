package main

import (
	"fmt"
	"strings"

	"github.com/ibanks42/goui-kit/gk"
	"github.com/ibanks42/goui-kit/gk/chart"
	"github.com/ibanks42/goui-kit/gk/editor"
	"github.com/ibanks42/goui-kit/gk/kit"
	"github.com/ibanks42/goui-kit/gk/s"
	"github.com/ibanks42/goui-kit/gk/table"
	"github.com/ibanks42/goui-kit/gk/theme"
)

type round8State struct {
	lineColl    editor.LineDecorationCollection
	lineProv    gk.RowSource
	lineAsked   int
	spacerAsked int
	spellAsked  int
	guessAsked  int
	learned     string
	known       map[string]bool
	tabMenuSrc  gk.RowSource
	tabMenuRows int
	linkAsk     gk.Ask[gk.TextLink, gk.Option[gk.TextLink]]
	linkAsked   int
	linkClicked string
	vlistSrc    gk.RowSource
	vlistScroll gk.VirtualListScrollHandle
	vlistRows   int
}

var r8 round8State

func init() {
	// line-decorations proves NewLineDecorations answers Ask queries for visible rows
	// and LineDecorationCollection.HasProvider/Clear/SetProvider/Dispose update state.
	modes["line-decorations"] = &mode{
		init: func(a *App, cx *gk.Cx) {
			r8 = round8State{}
			a.ed = editor.NewState(cx).DefaultValue("alpha\nbeta\ngamma\n").Build()
			r8.lineProv = gk.NewLineDecorations(cx, func(cx *gk.Cx, rows gk.Range) []gk.LineDecorationItem {
				r8.lineAsked++
				return []gk.LineDecorationItem{{
					Row:             rows.Lo,
					Background:      gk.Some(theme.Accent),
					GutterIcon:      "icons/plus.svg",
					GutterIconColor: theme.Primary,
				}}
			}, true)
			r8.lineColl = a.ed.CreateLineDecorationsCollection(cx, r8.lineProv)
			gk.Retain(cx, r8.lineColl)
		},
		view: editorBox,
		step: func(a *App, cx *gk.Cx) {
			has := r8.lineColl.HasProvider(cx)
			r8.lineColl.Clear(cx)
			cleared := r8.lineColl.HasProvider(cx)
			r8.lineColl.SetProvider(cx, r8.lineProv)
			reset := r8.lineColl.HasProvider(cx)
			r8.lineColl.Dispose(cx)
			disposed := r8.lineColl.HasProvider(cx)
			fmt.Printf("editor2 line-decorations asked=%d has=%v cleared=%v reset=%v disposed=%v\n",
				r8.lineAsked, has, cleared, reset, disposed)
		},
		script: "frame\nadvance 50\nframe\nframe\n" + stepScript,
	}

	// spacers proves NewSpacerProvider answers Ask queries, refreshes editor layout
	// so DisplayMap reflects the added spacer rows, and clears cleanly on None.
	modes["spacers"] = &mode{
		init: func(a *App, cx *gk.Cx) {
			r8 = round8State{}
			a.ed = editor.NewState(cx).DefaultValue("line1\nline2\nline3\n").Build()
			prov := gk.NewSpacerProvider(cx, func(cx *gk.Cx, lines gk.Range) []gk.SpacerItem {
				r8.spacerAsked++
				return []gk.SpacerItem{{
					Line:       0,
					Rows:       2,
					Above:      false,
					Background: gk.Some(theme.Accent),
				}}
			})
			a.ed.SetSpacerProvider(cx, gk.Some(prov))
		},
		view: editorBox,
		step: func(a *App, cx *gk.Cx) {
			lines := a.ed.DisplayMapBufferLineCount(cx)
			rows := a.ed.DisplayMapDisplayRowCount(cx)
			if a.step == 1 {
				fmt.Printf("editor2 spacers asked=%d lines=%d rows=%d padded=%v\n",
					r8.spacerAsked, lines, rows, rows > lines)
				a.ed.SetSpacerProvider(cx, gk.None[gk.RowSource]())
			} else {
				fmt.Printf("editor2 spacers cleared lines=%d rows=%d equal=%v\n",
					lines, rows, rows == lines)
			}
		},
		script: "frame\nadvance 50\nframe\nframe\n" + stepScript + "advance 50\nframe\nframe\n" + stepScript,
	}

	// spell-checker proves NewSpellChecker detects misspelled words via Ask,
	// pre-warms guesses for context menus, and invokes the learn callback on
	// input::LearnSpelling so the learned word is no longer misspelled.
	modes["spell-checker"] = &mode{
		init: func(a *App, cx *gk.Cx) {
			r8 = round8State{known: map[string]bool{"hello": true}}
			sc := gk.NewSpellChecker(cx,
				func(cx *gk.Cx, text string) []gk.Range {
					r8.spellAsked++
					var bad []gk.Range
					at := 0
					for _, part := range strings.Split(text, " ") {
						if part != "" && !r8.known[part] {
							bad = append(bad, gk.Range{Lo: at, Hi: at + len(part)})
						}
						at += len(part) + 1
					}
					return bad
				},
				func(cx *gk.Cx, word string) []string {
					r8.guessAsked++
					if word == "helo" {
						return []string{"hello"}
					}
					return nil
				},
				func(cx *gk.Cx, word string) {
					r8.learned = word
					r8.known[word] = true
				},
			)
			a.inp = editor.NewInputState(cx).DefaultValue("helo hello").SpellChecker(sc).Build()
		},
		view: inputBox,
		step: func(a *App, cx *gk.Cx) {
			if a.step == 1 {
				m, ok := a.inp.ContextMenuMisspelling(cx).Get()
				fmt.Printf("editor2 spell-checker asked=%d guesses_asked=%d found=%v word=%q guesses=%s\n",
					r8.spellAsked, r8.guessAsked, ok, m.Word, stringsText(m.Guesses))
				a.inp.Focus(cx)
				gk.DispatchAction(cx, gk.NewAction(cx, "input::LearnSpelling"))
			} else {
				_, stillBad := a.inp.ContextMenuMisspelling(cx).Get()
				fmt.Printf("editor2 spell-checker learned=%q still_bad=%v\n", r8.learned, stillBad)
			}
		},
		script: "frame\nadvance 50\nframe\nframe\nclick 34 72\nframe\nrclick 34 72\nframe\nadvance 50\nframe\nframe\n" +
			stepScript + "advance 50\nframe\nframe\n" + stepScript,
	}

	// release-012 proves TabBar.ContextMenu, ThemeRegistry.ThemePath, and
	// PlotWith(PlotOptions{AccessibilityLabel: ...}) wire and run cleanly.
	modes["release-012"] = &mode{
		init: func(a *App, cx *gk.Cx) {
			r8 = round8State{}
			r8.tabMenuSrc = gk.NewRowSource(cx, 2, func(cx *gk.Cx, at gk.RowAt) gk.Element {
				r8.tabMenuRows++
				return kit.RowMenu(gk.Div(), kit.NewPopupMenu().Label(fmt.Sprintf("Tab %d", at.Row)))
			})
		},
		view: func(a *App, cx *gk.Cx) gk.Element {
			tabs := kit.TabBar("tb").ContextMenu(r8.tabMenuSrc).
				Child(kit.Tab().Label("First")).
				Child(kit.Tab().Label("Second"))
			plot := gk.Div().W(gk.Px(120)).H(gk.Px(60)).Child(
				chart.PlotWith(chart.PlotOptions{AccessibilityLabel: "Revenue trend"},
					chart.NewPlotQuad(4, 4, 40, 20, theme.Primary, chart.QuadStyle{})),
			)
			return gk.VFlex(s.Gap2).Child(tabs).Child(plot)
		},
		step: func(a *App, cx *gk.Cx) {
			_, hasPath := gk.ThemeRegistryGlobal(cx).ThemePath(cx, "Default Light").Get()
			fmt.Printf("editor2 release-012 tab_menu_rows=%d theme_path_ok=%v\n", r8.tabMenuRows, !hasPath)
		},
		script: "frame\nrclick 36 72\nframe\nadvance 50\nframe\nframe\n" + stepScript,
	}

	// text-link proves TextView.Link rewrites links via Ask[TextLink, Option[TextLink]]
	// and drops links when returning None, with OnLinkClick receiving the rewritten URL.
	modes["text-link"] = &mode{
		init: func(a *App, cx *gk.Cx) {
			r8 = round8State{}
			r8.linkAsk = gk.NewAsk(cx, func(cx *gk.Cx, l gk.TextLink) gk.Option[gk.TextLink] {
				r8.linkAsked++
				if l.URL == "/intro" {
					return gk.Some(gk.TextLink{URL: "https://example.com/intro", Title: gk.Some("Intro")})
				}
				return gk.None[gk.TextLink]()
			})
		},
		view: func(a *App, cx *gk.Cx) gk.Element {
			return gk.Div().W(gk.Px(420)).Child(
				editor.BaseTextViewMarkdown("md-link", "[docs](/intro) and [drop](bad://x)").
					Link(r8.linkAsk).
					OnLinkClick(func(cx *gk.Cx, e gk.Event83) { r8.linkClicked = e.A0 }),
			)
		},
		step: func(a *App, cx *gk.Cx) {
			fmt.Printf("editor2 text-link asked=%d clicked=%q\n", r8.linkAsked, r8.linkClicked)
		},
		script: "frame\nadvance 50\nframe\nframe\nclick 30 66\nframe\n" + stepScript,
	}

	// vlist-sized proves VirtualListEl.TrackScroll, WithSizingBehavior,
	// WithItemToMeasureIndex, and StyleSized trait ops on DivEl all decode and run cleanly.
	modes["vlist-sized"] = &mode{
		init: func(a *App, cx *gk.Cx) {
			r8 = round8State{}
			r8.vlistScroll = table.NewVirtualListScrollHandle(cx)
			r8.vlistSrc = gk.NewRowSource(cx, 20, func(cx *gk.Cx, at gk.RowAt) gk.Element {
				r8.vlistRows++
				return gk.Div().InputSize(gk.SizeSmall).ButtonTextSize(gk.SizeMedium).
					Child(kit.Label(fmt.Sprintf("Row %d", at.Row)))
			})
		},
		view: func(a *App, cx *gk.Cx) gk.Element {
			sizes := make([][2]float32, 20)
			for i := range sizes {
				sizes[i] = [2]float32{200, 24}
			}
			return gk.VVirtualList("vl8", r8.vlistSrc, sizes).
				W(gk.Px(200)).H(gk.Px(80)).
				TrackScroll(r8.vlistScroll).
				WithSizingBehavior(gk.ListSizingBehaviorAuto).
				WithItemToMeasureIndex(0)
		},
		step: func(a *App, cx *gk.Cx) {
			r8.vlistScroll.ScrollToItem(cx, 15, gk.ScrollStrategyTop)
			baseH := r8.vlistScroll.BaseHandle(cx)
			fmt.Printf("editor2 vlist-sized rows=%d base_ok=%v\n", r8.vlistRows, gk.Handle(baseH) != 0)
		},
		script: "frame\nadvance 50\nframe\n" + stepScript + "frame\n",
	}
}
