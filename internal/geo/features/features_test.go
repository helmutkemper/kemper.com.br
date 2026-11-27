package features

import (
	"testing"

	"portfolio/internal/geo/tags"
)

func list(pairs ...string) []tags.Tag {
	var result []tags.Tag
	for i := 0; i+1 < len(pairs); i += 2 {
		result = append(result, tags.Tag{Key: pairs[i], Value: pairs[i+1]})
	}
	return result
}

func TestGet(t *testing.T) {
	object := list("amenity", "atm", "operator", "Banco do Brasil", "empty", "")
	if Get(object, "operator") != "Banco do Brasil" || Get(object, "missing") != "" || Get(object, "empty") != "" || Get(nil, "amenity") != "" {
		t.Fatal("Get returned the wrong value")
	}
}

func TestMoneyKind(t *testing.T) {
	cases := []struct {
		tags   []tags.Tag
		want   Money
		hasATM bool
	}{
		{list("amenity", "atm"), ATM, true},
		{list("amenity", "atm", "operator", "Bradesco"), ATM, true},
		{list("amenity", "bank", "atm", "yes"), BankWithATM, true},
		{list("amenity", "bank", "atm", "no"), Bank, false},
		{list("amenity", "bank"), Bank, false},
		{list("atm", "yes"), NotMoney, false}, // a shop that mentions a cash machine is not listed
		{list("amenity", "cafe"), NotMoney, false},
		{nil, NotMoney, false},
	}
	for _, test := range cases {
		got := MoneyKind(test.tags)
		if got != test.want || got.HasATM() != test.hasATM {
			t.Errorf("MoneyKind(%v) = %q (has ATM: %v), want %q (%v)", test.tags, got, got.HasATM(), test.want, test.hasATM)
		}
	}
}

func TestLabel(t *testing.T) {
	cases := []struct {
		tags []tags.Tag
		want string
	}{
		{list("amenity", "atm", "name", "Caixa 24h", "operator", "Itaú", "brand", "Banco24Horas"), "Banco24Horas"},
		{list("amenity", "atm", "name", "Caixa 24h", "operator", "Itaú"), "Itaú"},
		{list("amenity", "atm", "name", "Caixa 24h"), "Caixa 24h"},
		{list("amenity", "atm", "network", "Banco24Horas", "brand", ""), "Banco24Horas"},
		{list("amenity", "atm"), ""},
	}
	for _, test := range cases {
		if got := Label(test.tags); got != test.want {
			t.Errorf("Label(%v) = %q, want %q", test.tags, got, test.want)
		}
	}
}

func TestTransit(t *testing.T) {
	cases := []struct {
		tags                              []tags.Tag
		stop, station, route, master, way bool
	}{
		{tags: list("highway", "bus_stop", "name", "Parada 12"), stop: true, way: true},
		{tags: list("public_transport", "platform", "bus", "yes"), stop: true},
		{tags: list("public_transport", "platform", "train", "yes")},
		{tags: list("public_transport", "stop_position", "bus", "yes")}, // where the bus halts, not where people wait
		{tags: list("amenity", "bus_station"), station: true},
		{tags: list("type", "route", "route", "bus", "ref", "042"), route: true},
		{tags: list("type", "route", "route", "train")},
		{tags: list("route", "bus")}, // without type=route it is not a route relation
		{tags: list("type", "route_master", "route_master", "bus"), master: true},
		{tags: list("highway", "residential"), way: true},
		{tags: nil},
	}
	for _, test := range cases {
		if IsBusStop(test.tags) != test.stop || IsBusStation(test.tags) != test.station || IsBusRoute(test.tags) != test.route ||
			IsBusRouteMaster(test.tags) != test.master || IsStreet(test.tags) != test.way {
			t.Errorf("%v: stop %v, station %v, route %v, master %v, street %v", test.tags,
				IsBusStop(test.tags), IsBusStation(test.tags), IsBusRoute(test.tags), IsBusRouteMaster(test.tags), IsStreet(test.tags))
		}
	}
}

func TestCategories(t *testing.T) {
	cases := []struct {
		tags []tags.Tag
		want Category
	}{
		{list("amenity", "pharmacy", "name", "Farmácia Um"), CategoryPharmacy},
		{list("amenity", "atm"), CategoryATM},
		{list("amenity", "bank", "atm", "yes"), CategoryBank}, // what it is, not what it has
		{list("amenity", "clinic"), CategoryClinic},
		{list("shop", "bakery"), CategoryBakery},
		{list("shop", "lottery"), CategoryLottery},
		{list("amenity", "post_office"), CategoryPostOffice},
		{list("amenity", "parking"), CategoryParking},
		{list("shop", "supermarket", "amenity", "fuel"), CategoryFuel}, // the amenity decides, whatever the order
		{list("amenity", "fuel", "shop", "supermarket"), CategoryFuel},
		{list("amenity", "cafe", "shop", "bakery"), CategoryBakery}, // an amenity that is no category does not hide the shop
		{list("amenity", "cafe"), NoCategory},
		{list("shop", "bakery;pastry"), NoCategory}, // the value has to be the one of the rule
		{list("pharmacy", "yes"), NoCategory},       // the word in another key is not the rule
		{list("name", "Farmácia"), NoCategory},
		{nil, NoCategory},
	}
	for _, test := range cases {
		if got := CategoryOf(test.tags); got != test.want {
			t.Errorf("CategoryOf(%v) = %q, want %q", test.tags, got.ID(), test.want.ID())
		}
	}

	// Every category has a name for programs and one for people, no two
	// share a name, and each is found again by its name and by its own rule.
	all := Categories()
	if len(all) != 14 || all[0] != CategoryATM || all[len(all)-1] != CategoryParking {
		t.Fatalf("Categories() = %v", all)
	}
	seen := map[string]bool{}
	var set CategorySet
	for _, category := range all {
		rule := categories[category]
		if category.ID() == "" || category.Label() == "" || seen[category.ID()] || seen[category.Label()] {
			t.Errorf("category %d: id %q, label %q", category, category.ID(), category.Label())
		}
		seen[category.ID()], seen[category.Label()] = true, true
		if back, found := CategoryByID(category.ID()); !found || back != category {
			t.Errorf("CategoryByID(%q) = %d, %v", category.ID(), back, found)
		}
		if got := CategoryOf(list(rule.key, rule.value)); got != category {
			t.Errorf("the rule of %q gives %q", category.ID(), got.ID())
		}
		if set.Has(category) {
			t.Errorf("%q is in a set it was not put in", category.ID())
		}
		set = set.With(category)
		if !set.Has(category) {
			t.Errorf("%q is not in the set after With", category.ID())
		}
	}
	if _, found := CategoryByID(""); found {
		t.Error("the empty name is a category")
	}
	if _, found := CategoryByID("Pharmacy"); found {
		t.Error("names are matched without regard to case")
	}
	if NoCategory.ID() != "" || Category(200).ID() != "" || Category(200).Label() != "" {
		t.Error("what is not a category has a name")
	}
	if set.Has(NoCategory) || set.With(NoCategory) != set || set.With(Category(200)) != set || set.Has(Category(31)) || set.Has(Category(40)) {
		t.Error("a set holds what is not a category")
	}
	only := CategorySet(0).With(CategoryFuel)
	if !only.Has(CategoryFuel) || only.Has(CategoryPharmacy) || only.Has(CategoryParking) {
		t.Error("a set of one category holds another")
	}
}

func TestName(t *testing.T) {
	cases := []struct {
		tags []tags.Tag
		want string
	}{
		{list("amenity", "pharmacy", "brand", "Rede", "name", "Farmácia da Praça", "operator", "Dono"), "Farmácia da Praça"},
		{list("amenity", "pharmacy", "operator", "Dono", "brand", "Rede"), "Rede"},
		{list("amenity", "atm", "operator", "Banco do Brasil"), "Banco do Brasil"},
		{list("amenity", "atm", "name", "", "operator", "Itaú"), "Itaú"},
		{list("amenity", "atm", "network", "Banco24Horas"), ""},
		{nil, ""},
	}
	for _, test := range cases {
		if got := Name(test.tags); got != test.want {
			t.Errorf("Name(%v) = %q, want %q", test.tags, got, test.want)
		}
	}
}

func TestBuildings(t *testing.T) {
	for _, test := range []struct {
		pairs          [][2]string
		building       bool
		levels, height float64
	}{
		{[][2]string{{"building", "yes"}}, true, 0, 0},
		{[][2]string{{"building", "apartments"}, {"building:levels", "12"}, {"height", "36.5"}}, true, 12, 36.5},
		{[][2]string{{"building", "house"}, {"building:levels", "2.5"}, {"height", "7 m"}}, true, 2.5, 7},
		{[][2]string{{"building", "house"}, {"building:levels", "2,5"}, {"height", " 7,5m "}}, true, 2.5, 7.5},
		{[][2]string{{"building", "yes"}, {"building:levels", "three"}, {"height", "40 ft"}}, true, 0, 0},
		{[][2]string{{"building", "yes"}, {"building:levels", "0"}, {"height", "-3"}}, true, 0, 0},
		{[][2]string{{"building", "yes"}, {"building:levels", "NaN"}, {"height", "Inf"}}, true, 0, 0},
		{[][2]string{{"building", "yes"}, {"building:levels", "5000"}, {"height", "2000"}}, true, 0, 2000},
		{[][2]string{{"building", "no"}, {"building:levels", "3"}}, false, 3, 0},
		{[][2]string{{"building:part", "yes"}, {"height", "10"}}, false, 0, 10},
		{[][2]string{{"highway", "residential"}}, false, 0, 0},
		{nil, false, 0, 0},
	} {
		var list []tags.Tag
		for _, pair := range test.pairs {
			list = append(list, tags.Tag{Key: pair[0], Value: pair[1]})
		}
		levels, height := BuildingSize(list)
		if IsBuilding(list) != test.building || levels != test.levels || height != test.height {
			t.Errorf("%v: a building %v, %g levels, %g m; want %v, %g, %g", test.pairs, IsBuilding(list), levels, height, test.building, test.levels, test.height)
		}
	}
}
