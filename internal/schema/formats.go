package schema

import (
	"math"
	"regexp"
	"strconv"
)

type formatCheck struct {
	text   func(string) bool
	number func(float64) bool
}

// formats lists the formats ajv-formats knows. They follow ajv-formats except
// date-time, which follows the formats ECI documents. A nil entry is a format
// Ajv would enforce that this package does not implement; compiling it fails so
// a catalog update cannot silently weaken validation. Formats missing from this
// map are unknown to Ajv and ignored, as Ajv does with strict mode off.
var formats = map[string]*formatCheck{
	"date":                      {text: isDate},
	"time":                      {text: func(text string) bool { return isTime(text, true) }},
	"date-time":                 {text: isDateTime},
	"int32":                     {number: isInt32},
	"int64":                     {number: isInteger},
	"float":                     {number: func(float64) bool { return true }},
	"double":                    {number: func(float64) bool { return true }},
	"password":                  {text: func(string) bool { return true }},
	"binary":                    {text: func(string) bool { return true }},
	"byte":                      {text: byteFormat.MatchString},
	"uuid":                      {text: uuidFormat.MatchString},
	"iso-time":                  nil,
	"iso-date-time":             nil,
	"duration":                  nil,
	"uri":                       nil,
	"uri-reference":             nil,
	"uri-template":              nil,
	"url":                       nil,
	"email":                     nil,
	"hostname":                  nil,
	"ipv4":                      nil,
	"ipv6":                      nil,
	"regex":                     nil,
	"json-pointer":              nil,
	"json-pointer-uri-fragment": nil,
	"relative-json-pointer":     nil,
}

const clock = `(?:[01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9]`

var (
	byteFormat  = regexp.MustCompile(`^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$`)
	uuidFormat  = regexp.MustCompile(`(?i)^(?:urn:uuid:)?[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$`)
	datePattern = regexp.MustCompile(`^([0-9]{4})-([0-9]{2})-([0-9]{2})$`)
	// dateTimePattern matches the body date-times ECI documents: a date alone, a
	// T-separated time with an optional Z or offset, or a space-separated time
	// with an optional Z. The API answers 400 to fractional seconds.
	dateTimePattern = regexp.MustCompile(`^([0-9]{4}-[0-9]{2}-[0-9]{2})(?:T` + clock + `(?:Z|[+-](?:[01][0-9]|2[0-3]):[0-5][0-9])?| ` + clock + `Z?)?$`)
	timePattern     = regexp.MustCompile(`(?i)^([0-9]{2}):([0-9]{2}):([0-9]{2}(?:\.[0-9]+)?)(z|([+-])([0-9]{2})(?::?([0-9]{2}))?)?$`)
)

var daysInMonth = [...]int{0, 31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}

func isDate(text string) bool {
	matches := datePattern.FindStringSubmatch(text)
	if matches == nil {
		return false
	}
	year, _ := strconv.Atoi(matches[1])
	month, _ := strconv.Atoi(matches[2])
	day, _ := strconv.Atoi(matches[3])
	if month < 1 || month > 12 || day < 1 {
		return false
	}
	limit := daysInMonth[month]
	if month == 2 && year%4 == 0 && (year%100 != 0 || year%400 == 0) {
		limit = 29
	}
	return day <= limit
}

func isTime(text string, strictTimeZone bool) bool {
	matches := timePattern.FindStringSubmatch(text)
	if matches == nil {
		return false
	}
	hour, _ := strconv.Atoi(matches[1])
	minute, _ := strconv.Atoi(matches[2])
	second, _ := strconv.ParseFloat(matches[3], 64)
	zone := matches[4]
	sign := 1
	if matches[5] == "-" {
		sign = -1
	}
	zoneHour, _ := strconv.Atoi(matches[6])
	zoneMinute, _ := strconv.Atoi(matches[7])
	if zoneHour > 23 || zoneMinute > 59 || (strictTimeZone && zone == "") {
		return false
	}
	if hour <= 23 && minute <= 59 && second < 60 {
		return true
	}
	utcMinute := minute - zoneMinute*sign
	utcHour := hour - zoneHour*sign
	if utcMinute < 0 {
		utcHour--
	}
	return (utcHour == 23 || utcHour == -1) && (utcMinute == 59 || utcMinute == -1) && second < 61
}

func isDateTime(text string) bool {
	matches := dateTimePattern.FindStringSubmatch(text)
	return matches != nil && isDate(matches[1])
}

func isInt32(number float64) bool {
	return isInteger(number) && number <= math.MaxInt32 && number >= math.MinInt32
}

func isInteger(number float64) bool {
	return isFinite(number) && number == math.Trunc(number)
}
