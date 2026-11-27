package fullscan

import (
	"sort"

	"portfolio/internal/geo/distance"
	"portfolio/internal/geo/features"
	"portfolio/internal/geo/tags"
	"portfolio/internal/geo/waystore"
)

// PlaceQuery asks for the places of some categories around a point.
type PlaceQuery struct {
	LatE7, LonE7 int32
	Radius       float64 // metres
	Categories   features.CategorySet
}

// CategoryPlace is a place of one of the categories asked for.
type CategoryPlace struct {
	Object       string // "node" or "way"
	ID           int64  // id of the node or way in OpenStreetMap
	LatE7, LonE7 int32  // for a way, the centre of the box around it
	Meters       float64
	Category     features.Category
	Name         string // name, brand or operator, the first one present; often empty
}

// Places answers a query by reading every tagged node and every way: all the
// places of the categories inside the circle, nearest first.
func Places(stores Stores, query PlaceQuery) ([]CategoryPlace, error) {
	circle := distance.NewCircle(query.LatE7, query.LonE7, query.Radius)
	var found []CategoryPlace
	add := func(object string, id int64, latE7, lonE7 int32, list []tags.Tag) {
		category := features.CategoryOf(list)
		if !query.Categories.Has(category) || !circle.Contains(latE7, lonE7) {
			return
		}
		found = append(found, CategoryPlace{
			Object: object, ID: id, LatE7: latE7, LonE7: lonE7,
			Meters: circle.Distance(latE7, lonE7), Category: category, Name: features.Name(list),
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
	SortPlaces(found)
	return found, nil
}

// SortPlaces orders places from the nearest to the farthest. Two at the same
// distance keep one order, whatever order they were found in: nodes before
// ways, then by id.
func SortPlaces(places []CategoryPlace) {
	sort.Slice(places, func(a, b int) bool {
		if places[a].Meters != places[b].Meters {
			return places[a].Meters < places[b].Meters
		}
		if places[a].Object != places[b].Object {
			return places[a].Object < places[b].Object
		}
		return places[a].ID < places[b].ID
	})
}
