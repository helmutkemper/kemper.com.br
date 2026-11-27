package features

import "portfolio/internal/geo/tags"

// Category is a kind of place people look for by what it is: a pharmacy, a
// petrol station, a school. An object has one category, or none.
//
// The numbers are written in the index, next to the list of names they stand
// for: an index built with another list is not opened. A new category goes at
// the end.
type Category uint8

const (
	NoCategory Category = iota
	CategoryATM
	CategoryBank
	CategoryPharmacy
	CategoryHospital
	CategoryClinic
	CategoryFuel
	CategoryRestaurant
	CategoryBakery
	CategorySupermarket
	CategoryLottery
	CategorySchool
	CategoryPolice
	CategoryPostOffice
	CategoryParking

	categoryCount // one more than the last category
)

// categories says, for each category, the name programs use for it, the name
// people read, and the tag that marks an object as one. Only tags that leave
// no doubt are here.
var categories = [categoryCount]struct{ id, label, key, value string }{
	CategoryATM:         {"atm", "Caixa eletrônico", "amenity", "atm"},
	CategoryBank:        {"bank", "Banco", "amenity", "bank"},
	CategoryPharmacy:    {"pharmacy", "Farmácia", "amenity", "pharmacy"},
	CategoryHospital:    {"hospital", "Hospital", "amenity", "hospital"},
	CategoryClinic:      {"clinic", "Clínica ou posto de saúde", "amenity", "clinic"},
	CategoryFuel:        {"fuel", "Posto de combustível", "amenity", "fuel"},
	CategoryRestaurant:  {"restaurant", "Restaurante", "amenity", "restaurant"},
	CategoryBakery:      {"bakery", "Padaria", "shop", "bakery"},
	CategorySupermarket: {"supermarket", "Supermercado", "shop", "supermarket"},
	CategoryLottery:     {"lottery", "Lotérica", "shop", "lottery"},
	CategorySchool:      {"school", "Escola", "amenity", "school"},
	CategoryPolice:      {"police", "Delegacia ou posto policial", "amenity", "police"},
	CategoryPostOffice:  {"post_office", "Correios", "amenity", "post_office"},
	CategoryParking:     {"parking", "Estacionamento", "amenity", "parking"},
}

// byAmenity and byShop find the category of a tag value.
var byAmenity, byShop = map[string]Category{}, map[string]Category{}

func init() {
	for category := Category(1); category < categoryCount; category++ {
		rule := categories[category]
		switch rule.key {
		case "amenity":
			byAmenity[rule.value] = category
		case "shop":
			byShop[rule.value] = category
		default:
			panic("features: category " + rule.id + " has a rule this package cannot read")
		}
	}
}

// Categories returns every category, in the order they are listed to people.
func Categories() []Category {
	all := make([]Category, 0, categoryCount-1)
	for category := Category(1); category < categoryCount; category++ {
		all = append(all, category)
	}
	return all
}

// ID returns the name programs use for the category, such as "pharmacy", or
// "" for NoCategory and for a number that is not a category.
func (c Category) ID() string {
	if c >= categoryCount {
		return ""
	}
	return categories[c].id
}

// Label returns the name of the category for people, in Portuguese.
func (c Category) Label() string {
	if c >= categoryCount {
		return ""
	}
	return categories[c].label
}

// CategoryByID returns the category with the given name.
func CategoryByID(id string) (Category, bool) {
	for category := Category(1); category < categoryCount; category++ {
		if categories[category].id == id {
			return category, true
		}
	}
	return NoCategory, false
}

// CategoryOf classifies an object by its tags. An object that is two things
// at once, say a shop inside a petrol station mapped as one object, is what
// its amenity tag says.
func CategoryOf(list []tags.Tag) Category {
	found := NoCategory
	for _, tag := range list {
		switch tag.Key {
		case "amenity":
			if category, known := byAmenity[tag.Value]; known {
				return category
			}
		case "shop":
			if category, known := byShop[tag.Value]; known {
				found = category
			}
		}
	}
	return found
}

// CategorySet is a set of categories.
type CategorySet uint32

// With returns the set with one more category in it.
func (s CategorySet) With(category Category) CategorySet {
	if category == NoCategory || category >= categoryCount {
		return s
	}
	return s | 1<<category
}

// Has reports whether the category is in the set. NoCategory never is.
func (s CategorySet) Has(category Category) bool {
	return category != NoCategory && category < categoryCount && s&(1<<category) != 0
}

// Name returns what to call a place: its name, or else its brand or whoever
// runs it. Many places have none of the three.
func Name(list []tags.Tag) string {
	for _, key := range [...]string{"name", "brand", "operator"} {
		if value := Get(list, key); value != "" {
			return value
		}
	}
	return ""
}
