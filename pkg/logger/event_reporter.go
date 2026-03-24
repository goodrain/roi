package logger

type EventReporter struct {
	header       string
	report       func(string)
	currentKey   string
	currentLines []string
	hasHeader    bool
}

func NewEventReporter(header string, report func(string)) *EventReporter {
	if report == nil {
		report = func(string) {}
	}
	return &EventReporter{
		header: header,
		report: report,
	}
}

func (r *EventReporter) Update(key string, lines []string) {
	r.emitHeader()

	if r.currentKey != key {
		r.currentKey = key
		r.currentLines = nil
	}

	for i, line := range lines {
		if i >= len(r.currentLines) || r.currentLines[i] != line {
			r.report(line)
		}
	}

	r.currentLines = lines
}

func (r *EventReporter) Emit(line string) {
	r.emitHeader()
	r.report(line)
}

func (r *EventReporter) Success(line string) {
	r.emitHeader()
	r.report(line)
	r.currentKey = ""
	r.currentLines = nil
}

func (r *EventReporter) Failure(line string) {
	r.emitHeader()
	r.report(line)
	r.currentKey = ""
	r.currentLines = nil
}

func (r *EventReporter) emitHeader() {
	if r.hasHeader || r.header == "" {
		return
	}
	r.report(r.header)
	r.hasHeader = true
}
