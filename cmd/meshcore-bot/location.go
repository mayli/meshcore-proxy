package main

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type point struct{ lat, lon float64 }

const pair = `[+-]?[0-9]+(?:\.[0-9]+)?\s*,\s*[+-]?[0-9]+(?:\.[0-9]+)?`

var coordinates = regexp.MustCompile("^" + pair + "$")
var testMessage = regexp.MustCompile(`(?i)^test(?:\s+(?:(?:gps:|geo:|📍)\s*)?(` + pair + `))?$`)

func parsePoint(value string) *point {
	value = strings.TrimSpace(value)
	if !coordinates.MatchString(value) {
		return nil
	}
	a, b, _ := strings.Cut(value, ",")
	lat, e1 := strconv.ParseFloat(strings.TrimSpace(a), 64)
	lon, e2 := strconv.ParseFloat(strings.TrimSpace(b), 64)
	if e1 != nil || e2 != nil || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return nil
	}
	return &point{lat, lon}
}

// Great-circle distance on a sphere with Earth's mean radius.
func (p point) miles(q point) float64 {
	const rad = math.Pi / 180
	const radius = 3958.76
	x, y := math.Sin((q.lat-p.lat)*rad/2), math.Sin((q.lon-p.lon)*rad/2)
	a := x*x + math.Cos(p.lat*rad)*math.Cos(q.lat*rad)*y*y
	return 2 * radius * math.Asin(math.Sqrt(min(1, a)))
}

func (b *bot) testDistance(text, sender string, now time.Time) (string, bool) {
	match := testMessage.FindStringSubmatch(strings.TrimSpace(text))
	if match == nil {
		return "", false
	}
	if match[1] == "" {
		return b.advertDistance(sender, now), true
	}
	if from := parsePoint(match[1]); from != nil && b.location != nil {
		return b.distance(*from), true
	}
	return "", true
}

func (b *bot) distance(from point) string {
	distance := fmt.Sprintf("%.1f mi", b.location.miles(from))
	if b.distanceSuffix != "" {
		distance += " " + b.distanceSuffix
	}
	return distance
}
