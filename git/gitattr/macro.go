package gitattr

type MacroProcessor struct {
	macros        map[string][]*Attr
	didReadMacros bool
}

// NewMacroProcessor returns a new MacroProcessor object for parsing macros.
func NewMacroProcessor() *MacroProcessor {
	macros := make(map[string][]*Attr)

	// This is built into Git.
	macros["binary"] = []*Attr{
		{K: "diff", V: "false"},
		{K: "merge", V: "false"},
		{K: "text", V: "false"},
	}

	return &MacroProcessor{
		macros:        macros,
		didReadMacros: false,
	}
}

// ProcessLines reads the specified lines, returning a new set of lines which
// all have a valid pattern.  If readMacros is true, it additionally loads any
// macro lines as it reads them.
func (mp *MacroProcessor) ProcessLines(lines []Line, readMacros bool) []PatternLine {
	result := make([]PatternLine, 0, len(lines))
	for _, line := range lines {
		switch l := line.(type) {
		case PatternLine:
			attrs := make([]*Attr, 0, len(l.Attrs()))
			result = append(result, &patternLine{
				pattern:   l.Pattern(),
				lineAttrs: lineAttrs{attrs: mp.appendExpanded(attrs, l.Attrs())},
			})
		case MacroLine:
			if readMacros {
				mp.macros[l.Macro()] = l.Attrs()
			}
		}
	}
	mp.didReadMacros = mp.didReadMacros || readMacros
	return result
}

func (mp *MacroProcessor) appendExpanded(dst, attrs []*Attr) []*Attr {
	for _, attr := range attrs {
		macros := mp.macros[attr.K]
		if attr.V == "true" && macros != nil {
			dst = append(dst, macros...)
		} else if attr.Unspecified && macros != nil {
			for _, m := range macros {
				dst = append(dst, &Attr{K: m.K, Unspecified: true})
			}
		}

		// Git copies through aliases as well as expanding them.
		dst = append(dst, attr)
	}
	return dst
}

// ProcessMacros reads all the lines but only processes macro lines.
func (mp *MacroProcessor) ProcessMacros(lines []Line) {
	for _, line := range lines {
		switch l := line.(type) {
		case MacroLine:
			mp.macros[l.Macro()] = l.Attrs()
		default:
			continue
		}
	}
	mp.didReadMacros = true
}
