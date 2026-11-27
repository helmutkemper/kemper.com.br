package fullscan

import (
	"cmp"
	"slices"

	"portfolio/internal/geo/corridor"
	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/features"
	"portfolio/internal/geo/tags"
	"portfolio/internal/geo/waystore"
)

// AlongPlace is a place near a line. Its Meters are from the place to the
// point of the line nearest to it.
type AlongPlace struct {
	CategoryPlace
	Along float64 // metres of the line before that nearest point
	Left  bool    // the place is to the left of who travels the line
}

// PlacesAlong answers, by reading every node and way of the stores, what
// places of the categories asked for are within radius metres of a line, in
// the order of SortAlong. It is the reference the index is checked against.
func PlacesAlong(stores Stores, line corridor.Line, radius float64, categories features.CategorySet) ([]AlongPlace, error) {
	var found []AlongPlace
	add := func(object string, id int64, latE7, lonE7 int32, list []tags.Tag) {
		category := features.CategoryOf(list)
		if !categories.Has(category) {
			return
		}
		circle := distance.NewCircle(latE7, lonE7, radius)
		position, within := line.Measure(&circle, nil)
		if !within {
			return
		}
		found = append(found, AlongPlace{
			CategoryPlace: CategoryPlace{Object: object, ID: id, LatE7: latE7, LonE7: lonE7, Meters: position.Meters, Category: category, Name: features.Name(list)},
			Along:         position.Along, Left: position.Left,
		})
	}
	err := stores.Nodes.EachTagged(func(id int64, nodeTags []tags.Tag) bool {
		if node, known := stores.Nodes.Find(id); known {
			add("node", id, node.LatE7, node.LonE7, nodeTags)
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	err = stores.Ways.Each(func(_ int, way waystore.Way, wayTags []tags.Tag) bool {
		if len(way.Points) > 0 {
			latE7, lonE7 := BoxCenter(way.Points)
			add("way", way.ID, latE7, lonE7, wayTags)
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	SortAlong(found)
	return found, nil
}

// SortAlong puts places near a line in the order they are passed by who
// travels it: by where along the line each is nearest and, for those passed
// at the same point, the nearest first, nodes before ways, lower ids first.
func SortAlong(places []AlongPlace) {
	slices.SortFunc(places, func(a, b AlongPlace) int {
		if a.Along != b.Along {
			return cmp.Compare(a.Along, b.Along)
		}
		if a.Meters != b.Meters {
			return cmp.Compare(a.Meters, b.Meters)
		}
		if a.Object != b.Object {
			return cmp.Compare(a.Object, b.Object)
		}
		return cmp.Compare(a.ID, b.ID)
	})
}
