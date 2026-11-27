// Package features decides what an OpenStreetMap object is from its tags:
// an ATM, a bus stop, a bus route, a place of one of the categories people
// look for. The rules live in one place so that every part of the site, and
// the tools used to check it, agree on them.
package features

import (
	"strconv"
	"strings"

	"portfolio/internal/geo/tags"
)

// Get returns the value of the tag with the given key, or "" when the object
// does not have it.
func Get(list []tags.Tag, key string) string {
	for _, tag := range list {
		if tag.Key == key {
			return tag.Value
		}
	}
	return ""
}

// Money says how an object relates to getting cash.
type Money uint8

const (
	NotMoney    Money = iota
	ATM               // a cash machine mapped on its own: amenity=atm
	BankWithATM       // a bank branch that says it has a cash machine: amenity=bank with atm=yes
	Bank              // a bank branch that says it has none or does not say: amenity=bank
)

// String returns a short description for listings.
func (m Money) String() string {
	switch m {
	case ATM:
		return "atm"
	case BankWithATM:
		return "bank with atm"
	case Bank:
		return "bank"
	}
	return ""
}

// MarshalText writes the description in place of the number when the value
// goes into JSON.
func (m Money) MarshalText() ([]byte, error) { return []byte(m.String()), nil }

// HasATM reports whether cash can be taken out there, as far as the map says.
func (m Money) HasATM() bool { return m == ATM || m == BankWithATM }

// MoneyKind classifies an object by its amenity and atm tags.
func MoneyKind(list []tags.Tag) Money {
	switch Get(list, "amenity") {
	case "atm":
		return ATM
	case "bank":
		if Get(list, "atm") == "yes" {
			return BankWithATM
		}
		return Bank
	}
	return NotMoney
}

// Label returns the best name for whoever runs a place: the brand, or else
// the operator, the name or the network. Cash machines seldom have a name of
// their own; what identifies them is the bank.
func Label(list []tags.Tag) string {
	for _, key := range LabelKeys {
		if value := Get(list, key); value != "" {
			return value
		}
	}
	return ""
}

// LabelKeys are the tags Label looks at, in order of preference, for callers
// that search all of them.
var LabelKeys = [...]string{"brand", "operator", "name", "network"}

// IsBusStop reports whether the object is a place where passengers wait for
// a bus: highway=bus_stop, or public_transport=platform with bus=yes, the two
// ways mappers tag it.
func IsBusStop(list []tags.Tag) bool {
	if Get(list, "highway") == "bus_stop" {
		return true
	}
	return Get(list, "public_transport") == "platform" && Get(list, "bus") == "yes"
}

// IsBusStation reports whether the object is a bus terminal.
func IsBusStation(list []tags.Tag) bool { return Get(list, "amenity") == "bus_station" }

// IsBusRoute reports whether a relation is one direction or variant of a bus
// line: type=route with route=bus.
func IsBusRoute(list []tags.Tag) bool {
	return Get(list, "type") == "route" && Get(list, "route") == "bus"
}

// IsBusRouteMaster reports whether a relation groups the directions and
// variants of one bus line: type=route_master with route_master=bus.
func IsBusRouteMaster(list []tags.Tag) bool {
	return Get(list, "type") == "route_master" && Get(list, "route_master") == "bus"
}

// IsStreet reports whether a way is part of the road and path network.
func IsStreet(list []tags.Tag) bool { return Get(list, "highway") != "" }

// IsBuilding reports whether a way is the outline of a building: it has a
// building tag that does not say there is none. A part of a building
// (building:part) is not one.
func IsBuilding(list []tags.Tag) bool {
	kind := Get(list, "building")
	return kind != "" && kind != "no"
}

// BuildingSize returns how tall the map says a building is: its floors
// above the ground (building:levels) and its height in metres (height),
// each zero when the map does not say or what it says is not a number
// greater than zero. A height may be written with its unit, as "12 m";
// one written in another unit is not read.
func BuildingSize(list []tags.Tag) (levels, height float64) {
	return positive(Get(list, "building:levels")), positive(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(Get(list, "height")), "m")))
}

// positive reads a number greater than zero, and of a size a building can
// have; anything else is zero.
func positive(written string) float64 {
	value, err := strconv.ParseFloat(strings.Replace(written, ",", ".", 1), 64)
	if err != nil || !(value > 0) || value > 2000 {
		return 0
	}
	return value
}
