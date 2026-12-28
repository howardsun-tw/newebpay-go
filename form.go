package newebpay

import (
	"html/template"
	"io"
)

// Form is a signed browser form post. Render it with [Form.WriteHTML], or send
// it to a frontend as JSON and submit it there. It must reach NewebPay from the
// payer's browser: NewebPay refuses iframes, proxies and server-side posts with
// MPG02005. Build it when the payer is ready to pay, because its timestamp is
// valid for 120 seconds.
type Form struct {
	Action string      `json:"action"`
	Fields []FormField `json:"fields"`
}

// FormField is one hidden input.
type FormField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

var formPage = template.Must(template.New("form").Parse(`<!DOCTYPE html>
<html><head><meta charset="utf-8"><title>NewebPay</title></head>
<body><form id="newebpay" method="post" action="{{.Action}}">
{{range .Fields}}<input type="hidden" name="{{.Name}}" value="{{.Value}}">
{{end}}<noscript><button type="submit">前往付款</button></noscript>
</form><script>document.getElementById("newebpay").submit()</script></body></html>
`))

// WriteHTML writes a page that submits the form when it loads. The page uses
// an inline script, so a strict Content-Security-Policy blocks it; render the
// fields yourself in that case.
func (f *Form) WriteHTML(w io.Writer) error { return formPage.Execute(w, f) }
