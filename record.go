package newebpay

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// taipei is a fixed zone so the SDK does not need the host's tz database.
// Taiwan has had no daylight saving time since 1979.
var taipei = time.FixedZone("Asia/Taipei", 8*60*60)

// fields holds one flat set of parameters. Names are matched without case:
// NewebPay writes Status and status, Period and period, Extday and ExtDay for
// the same field, depending on the API.
type fields map[string]string

func (f fields) get(name string) string { return f[strings.ToLower(name)] }

func (f fields) has(name string) bool { _, ok := f[strings.ToLower(name)]; return ok }

// record is one decoded NewebPay payload in either RespondType.
type record struct {
	top       fields
	result    fields
	topRaw    map[string]string
	resultRaw map[string]string
}

// body returns the Result object when the payload has one. The String format
// of the MPG and card APIs puts the same parameters at the top level.
func (r record) body() fields {
	if len(r.result) > 0 {
		return r.result
	}
	return r.top
}

// raw is body with NewebPay's own spelling of the names.
func (r record) raw() map[string]string {
	if len(r.result) > 0 {
		return r.resultRaw
	}
	return r.topRaw
}

func decodeRecord(plain string) (record, error) {
	plain = strings.TrimSpace(plain)
	if strings.HasPrefix(plain, "{") {
		return decodeJSONRecord(plain)
	}
	return decodeFormRecord(plain)
}

func decodeJSONRecord(plain string) (record, error) {
	decoder := json.NewDecoder(strings.NewReader(plain))
	decoder.UseNumber() // keeps amounts and IDs exactly as NewebPay wrote them
	var object map[string]any
	if err := decoder.Decode(&object); err != nil {
		return record{}, errors.New("payload is not valid JSON")
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return record{}, errors.New("payload has data after the JSON object")
	}
	rec := newRecord()
	for name, value := range object {
		nested, isObject := value.(map[string]any)
		if !isObject {
			if err := add(rec.top, rec.topRaw, name, value); err != nil {
				return record{}, err
			}
			continue
		}
		if !strings.EqualFold(name, "Result") {
			continue
		}
		for name, value := range nested {
			if err := add(rec.result, rec.resultRaw, name, value); err != nil {
				return record{}, err
			}
		}
	}
	return rec, nil
}

func decodeFormRecord(plain string) (record, error) {
	values, err := url.ParseQuery(plain)
	if err != nil {
		return record{}, errors.New("payload is not a valid query string")
	}
	rec := newRecord()
	for name, list := range values {
		if len(list) != 1 {
			return record{}, fmt.Errorf("parameter %q appears more than once", name)
		}
		target, raw := rec.top, rec.topRaw
		if len(name) > len("Result[]") && strings.EqualFold(name[:len("Result[")], "Result[") && strings.HasSuffix(name, "]") {
			target, raw, name = rec.result, rec.resultRaw, name[len("Result["):len(name)-1]
		}
		if err := add(target, raw, name, list[0]); err != nil {
			return record{}, err
		}
	}
	return rec, nil
}

func newRecord() record {
	return record{top: fields{}, result: fields{}, topRaw: map[string]string{}, resultRaw: map[string]string{}}
}

func add(target fields, raw map[string]string, name string, value any) error {
	var text string
	switch value := value.(type) {
	case nil:
	case string:
		text = value
	case json.Number:
		text = value.String()
	case bool:
		text = strconv.FormatBool(value)
	default:
		// PHP writes an empty Result as []. It carries no parameters.
		return nil
	}
	key := strings.ToLower(name)
	if _, exists := target[key]; exists {
		return fmt.Errorf("parameter %q appears more than once", name)
	}
	target[key] = text
	raw[name] = text
	return nil
}

// reader converts parameters to typed values and keeps the first failure, so
// a malformed amount is reported and never becomes zero.
type reader struct {
	fields fields
	err    error
}

func (r *reader) fail(name, problem string) {
	if r.err == nil {
		r.err = fmt.Errorf("%s %s", name, problem)
	}
}

func (r *reader) str(name string) string { return strings.TrimSpace(r.fields.get(name)) }

func (r *reader) need(name string) string {
	value := r.str(name)
	if value == "" {
		r.fail(name, "is missing")
	}
	return value
}

// integer returns zero for an absent, null or empty parameter, and for the
// "-" NewebPay writes when there is no value.
func (r *reader) integer(name string) int64 {
	value := r.str(name)
	if value == "" || value == "-" {
		return 0
	}
	number, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		r.fail(name, "is not a whole number")
	}
	return number
}

func (r *reader) needInteger(name string) int64 {
	if r.need(name) == "-" {
		r.fail(name, "is missing")
	}
	return r.integer(name)
}

// time returns the zero time for an empty, "-" or "0000-00-00" value.
func (r *reader) time(name string) time.Time {
	value := r.str(name)
	if value == "" || value == "-" || strings.HasPrefix(value, "0000-00-00") {
		return time.Time{}
	}
	for _, layout := range []string{
		"2006-01-02 15:04:05",
		"2006-01-0215:04:05", // printed without the space in NDNF-1.2.6, 4.3.2
		"2006-01-02",
		"20060102150405",
		"20060102",
	} {
		if parsed, err := time.ParseInLocation(layout, value, taipei); err == nil {
			return parsed
		}
	}
	r.fail(name, "is not a readable time")
	return time.Time{}
}

// dates reads a comma-separated list of dates.
func (r *reader) dates(name string) []time.Time {
	value := r.str(name)
	if value == "" {
		return nil
	}
	var out []time.Time
	for _, part := range strings.Split(value, ",") {
		parsed, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(part), taipei)
		if err != nil {
			r.fail(name, "is not a list of dates")
			return nil
		}
		out = append(out, parsed)
	}
	return out
}
