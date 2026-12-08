# Geo module: node, way and relation stores

First module of the site: OpenStreetMap nodes, ways and relations stored on
disk in a layout that answers "where is node N?", "what is the shape of way
W?" and "which streets and stops make up bus route R?" in a few memory
accesses, with an almost empty process heap. Standard library only.

```
.osm.pbf ──► internal/geo/pbf ──► internal/geo/importer ──┬─► internal/geo/nodestore
             streaming decoder     one pass, three phases  ├─► internal/geo/waystore
                                                           └─► internal/geo/relstore

stores ──► internal/geo/nearby ───► "which cash machines are within 500 m?" in under a millisecond
stores ──► internal/geo/fullscan ─► the same answer by reading everything: the reference the index is checked against
stores ──► internal/geo/route ────► the fastest way by car between two points of a city

index ───► internal/api ──────────► the endpoints under /v1: one question each, all answering in one form
```

Two texts are written to be worked from.
[docs/data-files](docs/data-files/README.md) says how the OpenStreetMap file
becomes the files of the data folder: how it is decoded, what is written
from it in which order, and what every byte of the result is. "How a search
works", below, says how a question becomes an
answer, which files each step reads, and follows the search of a street by
its name, typed with mistakes, from the request to the result.

## From nothing

On a machine that has Go and this code, one command does all the rest:

```sh
go run ./cmd/geoserver -data data/geo      # then open http://localhost:8080
```

The server answers at once. If the data folder lacks something, it fetches
and builds it itself: until that is done every page of the site is shown
under a window that tells the steps as they go, and then the window goes
away and the site is there, at the same address, with no restart ("The
server sets itself up", below). The same work can be done
beforehand, without a server, by another command:

```sh
go run ./cmd/geosetup -data data/geo
```

`geosetup` does, in order, whatever is missing in the folder:

1. downloads the OpenStreetMap extract of the South of Brazil from Geofabrik
   (about 0.4 GB), under the name of the day it is of, as
   `data/geo/sul-YYMMDD.osm.pbf`, unless a copy of it, of any day, is
   already on the machine;
2. builds the stores and the index from it, as `geobuild` does, and then
   removes the extract from the data folder: nothing reads it again;
3. fetches the map of the region the pages open at, Porto Alegre and the
   cities around it, as `geotiles` does, installing `go-pmtiles` for it when
   that tool is not there.

Run again on a folder that is complete, it does nothing and asks nothing of
any server. Interrupted, it goes on from where it stopped: the next run asks
Geofabrik only for the bytes that are missing.

An extract that is already here is never downloaded again, however old it
is. Before downloading, `geosetup` looks for `sul-latest.osm.pbf`, or
`sul-` and the six digits of a day, in the data folder, in the folder it
is run from and in the Downloads folder of the user (`DOWNLOADS_DIR`, when
set), and uses what it finds, where it is. Newer data is a decision, not a
side effect: remove the old file, or name another with `-pbf`.

Once the stores are built, the extract in the data folder is removed. It is
the largest file there, 431 MB of the South, and it is read again only to
build the stores again, which only a change of their format asks for; that
day it is downloaded again. The rule goes by where the file is: what the
data folder has with the name of the extract goes, pieces of downloads
included, whether this run downloaded it or one that was interrupted did. A
copy that was found in another folder is somebody's file and is never
touched, and neither is a file named with `-pbf`. To keep an extract for the
next build, leave a copy in Downloads, or say `-keep-extract`.

`-pbf` names another extract, a file or an address; `-bbox` another region
for the map; `-no-map` leaves the map to the internet; `-keep-extract`
leaves the extract in the data folder. What it takes care
of, and how it was checked, is under "Setting up" below.

To follow it in a browser instead of in the terminal, give it the address
the site will be at:

```sh
go run ./cmd/geosetup -data data/geo -addr localhost:8080
```

While it works, http://localhost:8080 shows its steps: which one is being
done, for how long, and how much of the extract has come or has been read.
When it ends it gives the address up. `geoserver`, started then, takes it,
and the page that was open goes to the site by itself.

## The region: the South of Brazil, opened at Porto Alegre

Until 19 November 2026 the site held the whole of Brazil and opened at the
Marco Zero of Recife. It now holds the South (Paraná, Santa Catarina and Rio
Grande do Sul) and opens at the Mercado Público of Porto Alegre. The reason
is the size of the machine: the extract of the South is 0.4 GB where the
country is 2.1 GB, and the disk, the time to build and the memory of the
build follow it, so that it fits a small and cheap one. The home page says
so.

What changed is two defaults and the points the pages open at. The programs
are the same, and the whole country is one flag away:

| | Default | To have it otherwise |
|---|---|---|
| Extract, `-pbf` | `https://download.geofabrik.de/south-america/brazil/sul-latest.osm.pbf` | the whole of Brazil, as before: `-pbf https://download.geofabrik.de/south-america/brazil-latest.osm.pbf` |
| Map, `-bbox` | `-51.35,-30.27,-50.95,-29.85`: Porto Alegre, from Guaíba to Gravataí and from the south of the city to Canoas | Recife was `-35.10,-8.30,-34.78,-7.85`; the pages do not open there any more |
| Points of the pages | Mercado Público (`-30.0275, -51.2281`); by car, to the side of the Beira-Rio stadium on Avenida Padre Cacique (`-30.0647, -51.2335`); by bus, from a stop some 450 m south of the Mercado (`-30.031517, -51.2280538`) to one 3.1 km further south (`-30.0596265, -51.2286771`) | written in `cmd/geoserver/home.html`, `panel.html` and `game.html`, which starts at the Mercado; a test fails when one of them is outside the default map |

A data folder built before, from the whole of Brazil, keeps working: the
server serves what its folder holds and does not ask where it came from.
Only its map, cut around Recife, does not reach Porto Alegre, and
`go run ./cmd/geotiles -data data/geo` replaces it. To have the South
instead, give the server a folder that does not exist yet, or move the old
one away (`mv data/geo data/brasil`).

What is known of the South. On the author's Mac, on 19 November 2026, the
server set an empty folder up by itself, from the download on:

- the extract, `sul-261118.osm.pbf`, is 431.1 MB, and came in 1 min 45 s at
  4.1 MB a second. It arrived with the right size and another MD5 than the
  one Geofabrik publishes, on a single connection that was never taken up
  again; why, is not known. The setup removed it, the server waited its
  minute and asked again, and the second copy, which took 9 min 22 s at
  0.8 MB a second, had the published MD5;
- it holds 69,176,471 nodes, 5,634,793 ways and 90,677 relations, a fifth of
  the country's 338,597,211 nodes. The nodes were written in 2.0 s, the ways
  in 3.0 s, and the index was built in 2.0 s;
- the map of Porto Alegre is 23.6 MB, cut in 12 s;
- the program held 226 MB of memory of its own at most, and 13 MB after;
- all of it took 12 min 33 s, of which 11 were the two downloads. With one
  download at the speed of the first it would be about two and a half
  minutes.

With the extract of 11 June, around the Mercado Público the home page found
32 cash machines and banks within 500 m and 26 bus stops with 27 bus lines
within 200 m, the three questions in 0.9 ms together. The disk the folder
takes was not read; the page of observability shows it.

The geometry does not care about the latitude, and the tests that compare
the index with the scan now also run at Porto Alegre, 30 degrees south,
besides Recife, the equator, the antimeridian and the poles.

## Usage

```sh
# Build the three stores from an extract that is already here
go run ./cmd/geobuild -in sul-latest.osm.pbf -out data/geo -verify

# Look one node, way or relation up
go run ./cmd/geofind -data data/geo -id 240109189
go run ./cmd/geofind -data data/geo -way 4097656
go run ./cmd/geofind -data data/geo -relation 2207095

# Time random lookups on the real data
go run ./cmd/geofind -data data/geo -bench 5000000

# What the file holds: cash machines, bus stops, bus routes, streets
go run ./cmd/geoscan -data data/geo

# Cash machines within 500 m, bus stops and bus routes within 200 m of a point
go run ./cmd/geoscan -data data/geo -lat -30.0275 -lon -51.2281
go run ./cmd/geoscan -data data/geo -lat -30.0275 -lon -51.2281 -bank "banco do brasil"

# The same for two points, plus the bus routes that pass by both
go run ./cmd/geoscan -data data/geo -lat -30.0275 -lon -51.2281 -to-lat -30.0647 -to-lon -51.2335

# A whole city at once, to see how well it is mapped
go run ./cmd/geoscan -data data/geo -lat -30.0275 -lon -51.2281 -radius 15000 -bus-radius 15000

# The same questions answered from the index, and the index checked against the scan
go run ./cmd/geoscan -data data/geo -lat -30.0275 -lon -51.2281 -index
go run ./cmd/geoscan -data data/geo -lat -30.0275 -lon -51.2281 -check

# Where in a city the answers are richest: stops with the most bus lines, pairs with lines in common
go run ./cmd/geoscan -data data/geo -lat -30.0275 -lon -51.2281 -suggest 15000

# The fastest way by car between two points, with the line written for a map (geojson.io opens it)
go run ./cmd/georoute -data data/geo -lat -30.0275 -lon -51.2281 -to-lat -30.0647 -to-lon -51.2335 -geojson route.geojson

# The site: open http://localhost:8080; the demonstrations are listed there, and the first nine endpoints, on one page, are at /painel/
go run ./cmd/geoserver -data data/geo

# One of the endpoints, asked from the terminal: pharmacies within 300 m of a point
curl 'http://localhost:8080/v1/places/nearby?lat=-30.0275&lon=-51.2281&radius=300&categories=pharmacy'

# The site with another limit of use than 40 questions at once and 240 a minute for each visitor, or with none
go run ./cmd/geoserver -data data/geo -limit-at-once 20 -limit-per-minute 60
go run ./cmd/geoserver -data data/geo -limit-per-minute 0

# The visits to the pages are counted in data/geo/visits.csv. With a key they can also be read from another machine
VISITS_KEY=a-key-of-sixteen-characters-or-more go run ./cmd/geoserver -data data/geo
curl -H 'Authorization: Bearer a-key-of-sixteen-characters-or-more' http://localhost:8080/visitas.csv
go run ./cmd/geoserver -data data/geo -no-visits

# The site over HTTPS, at https://localhost:8443, with a certificate and its key (see "Over HTTPS")
go run ./cmd/geoserver -data data/geo -tls-cert cert.pem -tls-key key.pem

# The map of the city for that page, so that it needs no internet (needs go-pmtiles: see "The map without the internet")
go run ./cmd/geotiles -data data/geo

# Rebuild only the index, keeping the stores (after a change in what is indexed)
go run ./cmd/geobuild -out data/geo -index-only
```

From Go:

```go
nodes, err := nodestore.Open("data/geo")
ways, err := waystore.Open("data/geo")

node, found := nodes.Find(240109189) // no allocation, safe for concurrent use
if found && node.HasTags {
    nodeTags, err := nodes.Tags(node.ID)
    ...
}

var buffer []waystore.Point
way, found, err := ways.Find(4097656, buffer[:0]) // points are appended to the buffer
for _, point := range way.Points {
    draw(point.Lat(), point.Lon())
}
if way.Closed {
    // a ring: return to way.Points[0]
}

relations, err := relstore.Open("data/geo")
relation, found, err := relations.Find(2207095, nil)
for _, member := range relation.Members { // in the order of the route
    // member.Type (node, way, relation), member.ID, member.Role ("stop", "platform", ...)
}
```

## The data folder

`geobuild` reads the `.osm.pbf` file once and writes three stores; then it
makes the index, from the stores.

1. **While nodes arrive**, each goes to the node store: 8 bytes with its
   position, and its tags apart when it has some.
2. **At the first way** the node store is finished and memory-mapped, and
   from then on every way has the ids of its nodes replaced by their
   positions, looked up in it. A way is stored as its shape: reading one is
   one short sequential read, not one node lookup per point.
3. **At the first relation** the way store is finished, and relations are
   written with the ids of their members as they are.
4. **Then the index**: which places, bus stops, bus routes and streets are
   in each cell of a grid of a hundredth of a degree, read from the stores.

This needs all nodes to come before the ways and all ways before the
relations, each in ascending order of id, which is how planet files and
Geofabrik extracts are laid out. Anything else is refused. The three stores
are always produced, empty when the file has nothing for them. If a way
references a node the file does not contain (it happens where an extract was
cut along a border), that point is left out and counted in the build report.

**[docs/data-files](docs/data-files/README.md) is the detailed account** of
this part: how the `.osm.pbf` is decoded, what each phase does with each object,
the layout of every file to the byte, how the index is made, and a node, a
way and a relation of the Monaco extract followed from the bytes of the
source to the bytes of the result. It was checked by doing what it says: a
second program, which follows it and has none of the code of the project,
makes the 24 files from three different extracts, and each comes out equal,
byte for byte, to the one `geobuild` writes.

| File | Content | Size |
|---|---|---|
| `nodes.dir`, `ways.dir`, `relations.dir` | id index: one `uint32` per bucket of 256 ids, the position of the bucket's first id | 4 bytes per 256 ids of id space |
| `nodes.low`, `ways.low`, `relations.low` | id index: the low 8 bits of every id | 1 byte per object |
| `nodes.coord` | latitude, longitude (degrees × 1e7) and a has-tags flag, packed in a `uint64` | 8 bytes per node |
| `nodes.tagidx` | `(id, offset)` per tagged node, sorted by id | 16 bytes per tagged node |
| `nodes.tags` | the tags of the nodes that have some | variable |
| `ways.offset` | `(geometry offset, tag offset)` for every 8th way | 2 bytes per way |
| `ways.geom` | per way: length, point count and closed flag, then the points as zigzag varints of the difference to the previous point | about 4.5 bytes per point |
| `ways.tags` | per way: length, then its tags | variable |
| `relations.offset` | `(member offset, tag offset)` for every 8th relation | 2 bytes per relation |
| `relations.members` | per relation: length, member count, then for each member its type, its id as the difference to the previous one, and its role | 8.2 bytes per member on the Brazil extract |
| `relations.tags` | per relation: length, then its tags | variable |
| `near.spots` | one record per cash machine, bank and bus stop: cell, kind, position, id of the node or way | 24 bytes per place |
| `near.places` | one record per place of a category: cell, category, position, id of the node or way | 24 bytes per place |
| `near.transit` | one record per bus route member and cell it touches: cell, route, member | 32 bytes per record |
| `near.streets` | one record per way with a highway tag and cell it touches: cell, position of the way in the way store | 8 bytes per record |
| `near.buildings` | one record per way with a building tag: cell and position of the centre of the box around it, position of the way in the way store | 16 bytes per building |
| `nodes.meta.json`, `ways.meta.json`, `relations.meta.json`, `near.meta.json` | counts, sizes and format version of each set of files; written last, so it marks a complete build | tiny |

Objects are kept in ascending id order, and the position of an object is its
rank in that order. An id becomes a position without a search over the data:
`id >> 8` picks an entry of `*.dir`, two adjacent entries give a range of at
most 256 bytes of `*.low`, and `bytes.IndexByte` finds the id's low byte in
it. The cost does not grow with the number of objects, and an id costs one
byte instead of eight.

All files are memory-mapped read-only. The process allocates nothing for the
data; the operating system keeps the pages in use in RAM and drops them under
pressure.

## Questions answered by scanning

Package `fullscan` (command `geoscan`) answers the first questions of the site
without any index, in four passes over the stores:

1. every node: ids of the nodes within the radius of each point;
2. nodes with tags: cash machines, banks and bus stops, with their distance;
3. every way: ids of the ways that pass within the radius, testing each
   segment, because a long straight avenue crosses a circle between two of its
   points; banks and bus platforms drawn as outlines are located by the centre
   of the box around them;
4. every relation: bus routes (`type=route`, `route=bus`) with a member way or
   a member node among the ids kept in passes 1 and 3.

What counts as a cash machine, a bus stop or a bus route is decided in package
`features`, so that the scan and the indexed queries that come next agree.
Distances are great-circle distances on a sphere (package `distance`). Names
are compared without case or accents (package `textfold`): `-bank "itau"`
finds `Itaú` and `ITAÚ UNIBANCO`.

A scan costs a read of the whole country for every question. It exists for two
reasons: its totals show how complete the map is before anything is built on
it, and its code is short enough to be trusted, which makes its answers the
reference for the indexes.

## The index

Package `nearby` makes the questions above fast. It indexes only what they are
about: the cash machines, banks and bus stops, the places of the categories
people look for, the ways and stops of the bus routes, which streets pass
where, and where each building is. Names, tags and the shape of a street or
of a building stay in the stores and are fetched for the few objects that
reach an answer; only the questions about streets (a route, a search by name
and the roads around a point) read the stores for every candidate. How its
five files, `near.spots`, `near.places`, `near.transit`, `near.streets` and
`near.buildings`, are made and what their records are is in
[docs/data-files](docs/data-files/README.md); "How a search works", next,
says how they are read.

`geobuild` builds the index after the import, from the stores, in one pass
over the tagged nodes, the ways and the relations. An index refuses to open
with stores other than the ones it was built from.

The tests draw random maps (in Recife, on the equator, across the
antimeridian, in the Arctic and at the south pole), ask 250 random questions
of each and require the index to return exactly what the scan returns.
`geoscan -check` does the same comparison on real data.

## How a search works

Every question about a part of the map is answered in the same three steps,
and the files are made for them.

1. **A box picks the cells.** The question has a shape: a circle around a
   point, a strip along a line, the part of the map that is on the screen.
   The box around the shape touches some rows and columns of cells, and each
   of its rows is one run of consecutive cell numbers (two runs, when the box
   crosses the antimeridian).
2. **The cells pick the candidates.** An index file is sorted by cell, so the
   records of a run are together in it: a binary search finds the first, and
   reading goes on to the first record of a cell beyond the run. Each record
   read is a candidate. No file is read from its start, and the size of the
   country does not come into it: only how much there is under the box.
3. **A measure decides.** A candidate is in the answer when the measure says
   so (its distance to the centre, to the line; whether it passes through
   the box), taken with the code the full scan uses. The cells never decide.
   They are allowed a candidate too many, which costs a measure, and never
   one too few, which would lose an answer.

The stores then give what the answer shows, the names and the shapes, for
the objects that got that far.

A distance is the great-circle distance between two points on a sphere of
6,371,008.8 m of radius, by the haversine formula (package `distance`). A
line between two points of a way is straight in latitude and longitude, and
goes the short way around the Earth.

| Question | Candidates from | Decided by | Read from the stores |
|---|---|---|---|
| `/v1/places/nearby` | `near.places`, cells under the circle | the position in the record | the tags of the places of the page |
| `/v1/places/along` | `near.places`, cells under circles along the line | the position in the record, against the stretches of the line | the tags of the places of the page |
| `/v1/transit/stops/nearby` | `near.spots`, cells under the circle | the position in the record | the tags of the stops in the circle |
| `/v1/transit/lines/nearby`, `/v1/transit/connections` | `near.transit`, cells under the circle (two circles, for connections) | a stop, by the position in the record; a way, by its shape in `ways.geom` | `relations.tags` of the routes found |
| `/v1/routes` | `near.streets`, cells under a circle around the two points | nothing is left out: every street a car may use joins the graph | `ways.geom` and `ways.tags` of every candidate |
| `/v1/roads/nearby` | `near.streets`, cells under the circle | the tags in `ways.tags`: is it a street a car may use? Then the shape in `ways.geom`, against the circle | `ways.tags` and `ways.geom` of every candidate |
| `/v1/buildings/nearby` | `near.buildings`, cells under the circle | the centre in the record | `ways.geom` and `ways.tags` of the buildings of the page |
| `/v1/streets/search` | `near.streets`, cells under the box | the `name` in `ways.tags`, then the shape in `ways.geom` | `ways.geom` of the streets of the page |
| `/v1/transit/lines/path` | none: the line is asked for by its id | | `relations.members`, then `ways.geom` of each member way |
| `/v1/corridors`, `/v1/categories`, `/v1/dataset`, `/v1/metrics/requests`, `/v1/metrics/day`, `/v1/metrics/pages` | none | | nothing: geometry, a list in the program, numbers of the meta files, and counters in memory |
| `/v1/metrics/storage` | none | | nothing: the system is asked for the list of the data folder and the size of each file, and no file is opened |
| `/v1/metrics/volume`, `/v1/metrics/process` | none | | nothing: the system is asked about the volume the data folder is on, and the Go runtime about its memory |
| `/v1/metrics/limits` | none | | nothing: two numbers the server was started with and a counter in memory |

The questions about places and stops read 24 bytes for each candidate and
decide with them: the position is in the record. The three that start from
`near.streets` have 8 bytes for each candidate and go to the way store for
every one of them, which is why they cost more. On the Monaco extract, on a
cloud machine: places and stops within 600 m, 0.1 to 0.2 ms; the bus lines,
0.2 to 0.4 ms; the search of a street in a box of 4 by 5 km, 0.7 to 1 ms; the
111 roads a car may use within 300 m of a point, 0.9 ms, and the 967 within
2 km, 6 ms; a route across the town, 20 ms. The buildings are found as the
places are, by a position that is in the record, 16 bytes for each
candidate, and the way store is read for those of the page alone: the 92
buildings within 300 m of that point, 0.5 to 1 ms; the 1,000 nearest of the
2,585 within 1 km, 320 KB of outlines, 7 to 9 ms, and the 20 nearest of
them, 1 to 2 ms.

### Places by category

A category is a kind of place people look for by what it is. Package
`features` has the list, and the one tag that puts an object in each:

| Category | Tag | Category | Tag |
|---|---|---|---|
| `atm` | `amenity=atm` | `bakery` | `shop=bakery` |
| `bank` | `amenity=bank` | `supermarket` | `shop=supermarket` |
| `pharmacy` | `amenity=pharmacy` | `lottery` | `shop=lottery` |
| `hospital` | `amenity=hospital` | `school` | `amenity=school` |
| `clinic` | `amenity=clinic` | `police` | `amenity=police` |
| `fuel` | `amenity=fuel` | `post_office` | `amenity=post_office` |
| `restaurant` | `amenity=restaurant` | `parking` | `amenity=parking` |

An object has one category: when it has an `amenity` and a `shop` that are
both in the list, the amenity decides. A place drawn as a building is where
the centre of the box around it is.

`Index.Places` answers with the places of some categories inside a circle,
nearest first, one page at a time. All the places in the circle are measured
and put in order from the 24 bytes the index has of each; only those of the
page asked for have their names read from the stores. The order is total
(distance, then nodes before ways, then id), so the pages of an answer never
overlap or skip. The tests require every answer, whole and in pages, to be
the one `fullscan.Places` gives by reading everything.

The build prints how many places the map has of each category. That is the
number to look at before promising anything: OpenStreetMap is as complete as
its volunteers made it. For Monaco:

```
places:    337 by category
           atm 14, bank 13, pharmacy 23, hospital 5, clinic 0
           fuel 15, restaurant 77, bakery 12, supermarket 11, lottery 0
           school 16, police 14, post_office 18, parking 119
```

The names of the categories are written in `near.meta.json`. An index made
with another list is not opened, and `geosetup` builds it again: adding a
category to the list is all it takes.

Because the map is incomplete, a point picked by eye often has nothing mapped
around it: the first two points tried in Recife had no bus route within 200 m.
`geoscan -suggest` asks the questions at every bus stop of an area and lists
the stops with the most bus lines, and pairs of them with routes in common.

### Places along a line

What is on the way: the places of some categories within so many metres of a
line, in the order they are passed. The area is the one drawn around a route
to ask the question, a strip along each stretch of the line with a round end
at each of its points: every point up to the radius away from some point of
the line.

`nearby.PlacesAlong` answers in the two steps the index always takes. A box
picks the candidates: the line is cut in pieces of a kilometre, and the cells
under a circle around each piece are the only ones read. Then the distance
decides: each place of those cells is measured against the stretches that
come near its cell (`corridor.Line.Measure`), which gives how far it is from
the line, how much of the line comes before the nearest point, and on which
side it is. The answer is the one `fullscan.PlacesAlong` gives by measuring
every place against every stretch: the test compares them, measure by
measure, on lines of short and of very long stretches, in five parts of the
world.

Asking whether a place is inside a polygon drawn around the line gives the
same places, and less: no position along the line, no side, and a polygon
that has to be right before any answer is. So the polygon is only drawn.
`corridor.Line.Outline` finds the edge where it is: the distance to the line
is measured at the corners of a grid of squares an eighth of the radius wide,
and wherever one corner is within the radius and its neighbour is not, the
edge crosses between them. Joining the crossings gives rings that always
close and never cross, whatever the line does: turn back on itself, cross
itself, go around a block (the middle of the block comes out as a hole). An
edge made by moving each stretch sideways and joining the copies has none of
those guarantees on a road of short stretches. The test checks the drawing
against the measure: every point of the edge is at the radius from the line,
and random points are inside the rings exactly when the measure says they are
within the radius.

On the map of Monaco, for a route of 3.9 km and 196 points, 50 m to each
side: the places took 0.6 ms and the edge, 282 points, 15 ms. For a made-up
road of 36 km in 1,200 stretches the edge took 75 ms and 2,117 points.

### Streets by name

Which streets in this part of the map have a name like this one? It is the
search of someone typing: `avenu princese grace` has to find the Avenue
Princesse Grace.

How a name is compared with what was typed (package `fuzzy`):

- Both are folded first (package `textfold`): lower case, no accents, every
  run of punctuation and spaces a single space. `Rua D'Água` is `rua d agua`.
- Both are cut into words. The name is found when **every word typed is
  near some word of the name**. The order of the words does not count, and
  neither do the words of the name that were not typed: `aurora` finds Rua
  da Aurora.
- How near two words are is how many typing mistakes turn one into the
  other: a letter too many, a letter missing, a letter in the place of
  another, or two letters next to each other swapped, each counting one.
  `princese` is one mistake from `princesse`; `auorra`, one from `aurora`.
- A word may have as many mistakes as `typos` says, 0, 1 or 2, and a short
  word fewer, because a short word with two letters changed is another word:

  | Letters in the word typed | Mistakes it may have |
  |---|---|
  | 1 or 2 | none |
  | 3 to 5 | 1 at most |
  | 6 or more | 2 at most |

- The typos of a name are, for each word typed, the mistakes to the word of
  the name nearest to it, added up. The names with the fewest come first.

The mistakes between two words are counted with the table every textbook has
for it, filled row by row: the cell of row i and column j is the number of
mistakes between the first i letters of one word and the first j of the
other, and comes from the cell before it (a letter too many), the one above
(a letter missing), the one above and before (the same letter, or one
changed) or, when the last two letters are the same two swapped, the one two
rows above and two columns before. Three rows are kept, and words whose
lengths differ by more than two are not compared at all.

The steps (`Index.StreetsNamed`), with what each reads:

1. **The box picks the cells**, as in every search. Nothing else limits the
   work, which is why a box is 0.3 degree a side at most.
2. **`near.streets` gives the ways**: one binary search for each row of the
   box, and the records from there to the end of the run, 8 bytes each. A
   street is filed under every cell it touches, so the positions are sorted
   and each is kept once.
3. **`ways.tags` gives the name of each way, and nothing else of it.** The
   tag record is walked key by key until `name`, and its value is used where
   it lies in the file: only a name seen for the first time is copied. A way
   with no name is dropped here.
4. **Each different name is compared once** with what was typed, and the
   verdict is kept under the name. A street is drawn in many ways, and many
   streets of a town share a name: for all but the first, the comparison is
   a lookup in a table.
5. **`ways.geom` gives the shape of the ways whose name is alike**, and the
   shape is tested against the box: a way is in when one of its segments has
   a point in the box. The cells brought ways that only pass near it, and a
   street can cross the screen without having a corner on it.
6. **The names with a way in the box are the streets found.** They are put
   in order (by typos, then by the folded name, then by the name as it is
   written) and the page asked for is cut.
7. **For the streets of the page, the ways are put end to end**
   (`fullscan.JoinWays`). The map draws a street in pieces, in no order and
   in either direction. Taken in ascending order of id, each piece not yet
   used starts a line, which grows at either end with the first piece that
   starts or ends at exactly that position, turned around when it is drawn
   the other way, until none does. A piece that ends where it starts (a
   roundabout) is a line by itself. A street in twelve pieces comes out as
   one stretch, or as two when it has a lane for each direction. Each
   stretch gets its length: the distances between its points, added up and
   rounded to the metre.

One search, followed on the Monaco extract:

```
GET /v1/streets/search?name=avenu+princese+grace&typos=1&south=43.72&west=7.40&north=43.76&east=7.45

what was typed    avenu (5 letters: 1 mistake at most), princese (8: 1 of the 2 it could have,
                  because typos is 1), grace (5: 1)
the box           rows 13,372 to 13,376 and columns 18,740 to 18,745: 30 cells
near.streets      3,523 records in all; 5 binary searches, one a row, find
                  351 + 943 + 673 + 294 + 162 = 2,423 records, of 2,122 different ways
ways.tags         2,122 names asked for; 903 ways have one
compared          406 different names; one is like what was typed:
                  avenu/avenue 1, princese/princesse 1, grace/grace 0: 2 typos
ways.geom         the 19 ways called Avenue Princesse Grace; all pass through the box
put end to end    5 stretches: 1,069 m, 201 m, 1,060 m, 1,049 m and 31 m
the server took   0.7 to 1 ms
```

The work grows with the streets under the box and not with the country:
step 3 is the one that costs, a read in `ways.tags` for each way. That is
also why the search has a box: the index has no file of names. A search of
the whole country would need one, sorted to be found by its words (see
"Limits and trade-offs").

What is one street: the ways with a `highway` tag and the same `name`,
written the same. Two streets of the same name in different quarters come
as one item with the stretches of both, when the box holds both.

The tests compare the pieces with something done another way. The count of
mistakes is checked against its definition, written with no table. The test
of a segment against a box is checked against the textbook one (an end
inside, or a crossing with one of the four sides), on 200 thousand figures
moved all around the Earth. And on invented maps of 1,500 streets with names
a mistake or two away from each other, in the five parts of the world of the
other tests, 600 searches in each have to give, whole and in pages, exactly
what `fullscan.StreetsNamed` gives by reading every way of the map.

## Routes

Package `route` (command `georoute`) finds the fastest way by car between two
points. It keeps no graph of the country. For each request it:

1. asks the index for the streets under a circle around the two points, with
   room to go around a river (1.5 km, or 30% of the distance if that is more);
2. reads their shape and tags from the way store, keeps the ones a car may
   use, and joins them into a graph in memory: every point of a street is a
   node, and two streets are joined where they have a point at exactly the
   same position;
3. steps from each of the two points onto the nearest street, in the middle
   of the block if that is where it falls, respecting one-way streets. A
   point right where two streets pass tries both. When the nearest street
   leads nowhere (a yard cut off from the streets around it), the streets up
   to 50 m farther are tried, and the answer says how far from the point the
   route starts;
4. runs Dijkstra's algorithm on travel time, settling pieces of street
   instead of corners: knowing by which street a corner was reached is what
   lets a turn cost time. A turn of 45 degrees or more at a junction costs
   6 s and turning around on a street 30 s; a bend, where there is nothing to
   choose, costs nothing.

The cost of turning came from the first route looked at on the map of Recife:
on an avenue with two carriageways the route ran along the left one and
crossed to the right one, by 14 m of a cross street, where the avenue goes on
to a bridge. With free turns that zigzag was as good as taking the right
carriageway from the start. `TestStaysOnItsCarriageway` draws that junction.

Streets that meet share a node in OpenStreetMap, and a bridge shares none
with the road under it, so joining by position tells the same story as
joining by node id, which the way store does not keep.

The car profile is short: the kinds of street a car may use, each with an
assumed speed (from 90 km/h on motorways to 25 km/h on residential streets) that a
`maxspeed` in km/h replaces; `oneway`, with motorways and roundabouts one-way
by default; and no entry where `access`, `vehicle`, `motor_vehicle` or
`motorcar` say `no` or `private`.

Two tests compare the router with something built differently. On random
towns, every route has the travel time found by Bellman-Ford on the same
streets joined by node id, with the rule for turns written a second time. On
the Monaco extract, 150 random pairs of street nodes were given to a second
router, written in Python on pyosmium and node ids: 126 routes, with 983 turns
charged between them, had the same travel time to a billionth of a second; of
the 23 pairs with no route between the exact nodes, 15 had none for this
router either and 8 got a route from a street close by, as described above.
One route was 41 s slower than the reference: the faster way used a road
outside the 2.8 km that were read around the two points, and with 4 km read
the times were the same. The first run of the tests on arm64 found a start,
placed exactly under a viaduct, that stepped onto the viaduct on one processor
and onto the street on the other: the reason ties are tried on both.

### Roads around a point

`GET /v1/roads/nearby` gives the streets the router works with, before it
joins them: every street a car may use that passes within so many metres of
a point, by the same reading of the tags (`Router.Roads`, beside the router,
in package `route`). It is there for whoever wants to move along the streets
of a place and not only be told the way: the first to ask is a driving game
that is being made for the site, which builds its road from the streets
under the car and asks again as the car goes on.

A road is one way of OpenStreetMap, whole: also the part of it beyond the
radius, in the order it is drawn, and a road that goes around (a roundabout)
ends at the point it starts from. It is not cut at its crossings. That keeps
the answer the same thing every time: a road has the id the map gives it,
and two questions asked from points near each other bring the same roads,
with the same ids and the same lines, where their circles overlap. Cut at
the crossings, a piece would depend on which other roads were in the circle,
and would need an id made up for it.

Whoever asks joins the roads, by the rule of the router: two roads meet
where their lines have a point at the same position, which can be anywhere
along a line and not only at its ends. Every road that passes within the
radius is in the answer, so every crossing inside the circle is known in
full; of a crossing outside it, on the part of a road that goes on beyond,
only the roads that also come into the circle are known. A list that goes on
(`next`) has to be asked to the end before the roads are joined.

The answer writes positions with six decimals, 11 cm, and the stores keep
seven. Two points of the map less than that apart can read as one, and two
roads that only pass that close would then seem to meet. Among the 15,677
positions of the streets a car may use in the Monaco extract there is one
such pair, of two nodes 1.4 cm from each other.

The endpoint was compared with the extract read another way. A program in
Python, kept out of the repository, reads the Monaco file with pyosmium,
writes the rule for what a car may use a second time, measures on a flat
sheet laid at the point asked, and asks the server 400 questions at random
points, with radii from 1 to 2000 m and limits from 1 to 1000, following
`next` to the end. The roads within each radius were the same on both sides,
and the 17,437 that came were equal field by field: name, kind, direction,
every point of the line, the distance to the metre and the nearest point.
The 23 roads that fell within half a metre of a radius were left out of the
comparison, since the two sides measure differently. In the tests of the
repository, `TestRoadsAgainstScan` compares what comes through the index
with every way of the store, read one by one, on 900 streets drawn at
random.

### Buildings around a point

`GET /v1/buildings/nearby` gives the outlines of the buildings around a
point: every building whose centre is within so many metres of it, the
nearest first. It is there for the driving game, which draws them as blocks
beside the road, and for whoever wants to show a place as more than its
streets.

A building is a way of OpenStreetMap with a `building` tag that does not say
`no`, and more than two points: a house, a tower, a shed, whatever the map
has drawn. A part of a building (`building:part`) is not one. A building the
map draws as a relation, with a courtyard for a hole or in several pieces,
is left out: its outline is not one ring, and the answer would need another
shape for it. An outline the map left open is closed by the answer.

A building is found, and measured to, by the centre of the box around its
outline, as a place drawn as a building is. That is one record of 16 bytes
for each building, in one cell, with the centre in it (`near.buildings`):
the buildings in a circle are found, measured and put in order without the
stores, and the way store is read only for the outlines and the tags of
those of the page. The price is that the radius says where the centres are.
A long building whose centre is beyond the radius is not in the answer even
when a wall of it is inside the circle, and whoever draws a street asks a
little wider than what is to be drawn.

How tall a building is, is what the map says, when it says: `levels` from
`building:levels` and `height`, in metres, from `height`, a number or a
number followed by `m`. Each is zero when the map says nothing, or something
that is not a number greater than zero. Few buildings say it: of the 23,339
of the Monaco test extract, one does. Whoever draws them chooses a height
for the others.

The endpoint was compared with the extract read another way, as the roads
were. A program in Python, kept out of the repository, reads the Monaco file
with pyosmium, writes a second time the rule for what a building is and the
reading of the two numbers, measures along the great circle with a formula
of its own, and asks the server 1,500 questions, most of them where the
buildings are, with radii from 1 to 1000 m and limits from 1 to 1000,
following `next` to the end. The buildings within each radius were the same
on both sides, in the same order, and the 551,020 that came were equal field
by field: name, kind, levels, height, the centre, every point of the outline
and the distance to the metre. The 1,418 that fell within half a metre of a
radius were left out of the comparison. In the tests of the repository,
`TestBuildingsAgainstScan` compares what comes through the index with every
way of the store, read one by one, on five maps drawn at random, with 300
questions asked of each.

## The API

Package `api` serves the endpoints under `/v1`. Each answers one question and
nothing else; a page that needs two things asks twice.

| Endpoint | The question |
|---|---|
| `GET /v1/categories` | What kinds of place can be asked for? |
| `GET /v1/places/nearby` | What places of these categories are within so many metres of this point? |
| `POST /v1/places/along` | What places of these categories are within so many metres of this line? |
| `GET /v1/routes` | What is the way from this point to that one? |
| `POST /v1/corridors` | What is the area within so many metres of this line? |
| `GET /v1/streets/search` | Which streets in this box have a name like this one? |
| `GET /v1/roads/nearby` | Which streets can a car use within so many metres of this point? |
| `GET /v1/buildings/nearby` | Which buildings are within so many metres of this point? |
| `GET /v1/transit/stops/nearby` | What bus stops are within so many metres of this point? |
| `GET /v1/transit/lines/nearby` | What bus lines pass within so many metres of this point? |
| `GET /v1/transit/lines/path` | What way does this bus line take? |
| `GET /v1/transit/connections` | What bus lines link these two points with no change of bus? |
| `GET /v1/dataset` | What data is this server answering from? |
| `GET /v1/metrics/requests` | What did each endpoint answer since the server started? |
| `GET /v1/metrics/day` | What was answered in each quarter of an hour of the last day? |
| `GET /v1/metrics/pages` | How many times was each page of the site opened since the server started, and when last? |
| `GET /v1/metrics/storage` | How much room does the data take on the disk, file by file? |
| `GET /v1/metrics/volume` | How large is the volume the data is on, and how much of it is free? |
| `GET /v1/metrics/process` | What does the server hold of the machine right now? |
| `GET /v1/metrics/limits` | How much may one visitor ask, and how many requests were turned away? |

Every answer has one form, whatever the endpoint and whether or not it went
well:

```json
{"meta": {"next": "20"}, "data": [ ... ]}
{"meta": {}, "data": []}
{"meta": {"error": {"code": "bad_parameter", "message": "radius: must be a whole number from 1 to 5000", "parameter": "radius"}}, "data": []}
```

- `data` is always a list, of one kind of thing per endpoint: empty when
  there is nothing to give, never `null`. A client in a language with strict
  types reads every answer with one structure.
- `meta` is always an object. A key is in it only when it has something to
  say: `error` when the request failed, `next` when the list goes on.
- The HTTP status says whether it went well: 200, 400 for a request that is
  wrong, 404 for what does not exist, 422 for a request that is right and
  has no answer (no way between the two points), 429 for a visitor that
  asked too much in a short time (see "The limit of use"), 500 when the
  fault is the server's. It arrives before the body, so a client can decide
  without reading JSON. The `code` of an error is for programs and does not change;
  the `message` is for the person writing the program.
- A list that goes on is asked for again with the same parameters and
  `after=` the value of `next`. The value means nothing outside that.

The values:

| Kind | How it is written | Example |
|---|---|---|
| text | a string; empty when the map does not know it | `"name": ""` |
| identifier | a string, kept and sent back as it came | `"id": "n4123456789"` |
| measure | a whole number, with the unit in the name of the key | `"meters": 142` |
| point | an object, in degrees with six decimals (11 cm) | `"at": {"lat": -8.06402, "lon": -34.87231}` |
| line | a list of pairs `[lon, lat]`, the order GeoJSON uses | `"line": [[-34.9, -8], [-34.894, -8]]` |
| area | a list of rings, each a line that ends where it starts: the outside, then the holes | `"area": [[[-34.9, -8], ...]]` |
| instant | a string, in UTC | `"builtAt": "2026-11-11T18:03:52Z"` |
| one of a set | a string out of a closed list | `"category": "pharmacy"` |

Identifiers are text because the numbers of the nodes of OpenStreetMap passed
32 bits long ago, and an `Int` in Kotlin does not hold them. Points and lines
are the only numbers with a decimal point. A line is the one place where a
position is not an object with names: a route has hundreds of them, and in
that order it is handed to a map as it came.

In the items of `data` every key is always there. A thing has one shape
wherever it appears: a place is the same object in every endpoint, and what
belongs to the question, such as how far it is, stands beside it. So do a bus
stop, under `stop`, and a bus line, under `transitLine`:

```json
{"place": {"id": "n3087473845", "name": "Bughin", "category": "pharmacy", "at": {"lat": 43.73983, "lon": 7.424074}}, "meters": 164}
{"transitLine": {"id": "r2207095", "ref": "1", "name": "Monaco-Ville - Saint-Roman", "network": ""}, "direction": "forth"}
```

New endpoints, keys, values of a closed list and error codes may appear at
any time; a client lets pass what it does not know. Within `/v1` no key goes
away or changes its name, type, unit or meaning. A parameter the endpoint
does not have is refused, and so is a query string that cannot be read whole:
a mistyped name would otherwise be answered with a default, as if nothing
were wrong.

A question about a line is asked with POST, because a line does not fit in
an address: the parameters go in the body, as a JSON object, with the names
and the rules they would have in a query string. A number is a number, a
list is a list, and `after` is the text `next` came as. A body that is not a
JSON object, or is larger than 1 MB, is refused with the code `bad_body`.

```json
{"line": [[-34.9, -8], [-34.894, -8]], "radius": 50, "categories": ["fuel", "restaurant"], "limit": 20}
```

`GET /v1/places/nearby` takes `lat` and `lon`; `categories`, one or more of
the ids `/v1/categories` lists, separated by commas; `radius` in metres, from
1 to 5000, 300 when left out; `limit`, from 1 to 100, 20 when left out; and
`after`. Distances are in a straight line. The time the server took is in the
`Server-Timing` header, not in the answer.

`GET /v1/routes` takes `from_lat`, `from_lon`, `to_lat` and `to_lon`, and
`mode`, which today can only be `car` and is `car` when left out. The answer
is a list for the day there are alternatives; today it has one route:

```json
{"mode": "car", "meters": 994, "seconds": 143, "startMeters": 0, "endMeters": 0,
 "steps": [{"name": "Rua Um", "meters": 661}, {"name": "Rua Dois", "meters": 334}],
 "line": [[-34.9, -8], [-34.894, -8], [-34.894, -7.997]]}
```

`meters` is along the streets and `seconds` is the time at the speed of each
kind of street, turns included, with no traffic and no lights. A route starts
and ends on a street: `startMeters` and `endMeters` say how far from it each
of the two points is. `steps` are the streets taken, in order, a street
without a name with `""`. When there is no route the status is 422 and the
`code` says why: `no_street_near_from` or `no_street_near_to` (no street a
car can use within 500 m of that point), `no_route` (the streets around the
two points do not connect) or `too_far` (more than 60 km in a straight line).

`POST /v1/places/along` takes `line`, as `/v1/routes` gives it, of 2 to
10,000 points and up to 150 km; `radius`, the metres to each side of the
line, from 10 to 500, 50 when left out; `categories`, `limit` and `after`.
The places come in the order they are passed by who travels the line:

```json
{"place": {"id": "n1790048569", "name": "", "category": "fuel", "at": {"lat": 43.73198, "lon": 7.417847}},
 "alongMeters": 975, "meters": 17, "side": "left"}
```

`alongMeters` is how much of the line comes before the point of it nearest
to the place, `meters` is from the place to that point, and `side` is `left`
or `right` for who travels the line. A line that passes by a place twice
tells it once, where it comes nearest and, when it comes equally near, the
first time. The endpoint does not know what a route is: the way of a bus, a
street to be closed and the track of a telephone are lines too.

`POST /v1/corridors` takes the same `line` and `radius` and gives the area
`/v1/places/along` looks in, to be drawn: one item, with `area`. The panel
asks it when told to draw the area of a search. The two agree to about a
hundredth of the radius: the area is a drawing of the measure, with a point
every seven degrees or so on its round parts (see "Places along a line").

`GET /v1/streets/search` takes `name`, what was typed of the name of a
street; `typos`, how many typing mistakes each word may have, from 0 to 2,
and 1 when left out; and a box, `south`, `west`, `north` and `east` in
degrees: the part of the map to search, which a page that shows a map fills
with what it shows. It lists the streets that pass through the box and have a
name like the one typed, each under `street`, with its `name` as the map
writes it and its `stretches` (the pieces of it in the box, put end to end,
each with `meters` and a `line`), and `typos` beside it: the mistakes between
the two names. The nearest names come first, and those as near as each other
in the order of the alphabet. It takes `limit` and `after` too. What counts
as a mistake, how many a short word may have and the steps of the search are
under "Streets by name".

A box is 0.3 degree a side at most, some 33 km: a larger one is refused, as a
wrong `north` or `east`. A box whose `west` is east of its `east` goes across
the antimeridian.

`GET /v1/roads/nearby` takes `lat`, `lon`, `radius` from 1 to 2000 metres,
300 when left out, `limit` from 1 to 1000, 20 when left out, and `after`. It
lists the streets a car may use that pass within the radius, the nearest
first, each under `road`: its `id`, its `name` (empty for a street without
one), its `kind` in the words of OpenStreetMap (`residential`, `primary`,
`motorway_link` and the others the router knows), its `direction` and its
`line`. Beside the road, what belongs to the question: `meters` from the
point to the road and `nearest`, the point of the road that is that near,
which is on the line and need not be one of its points. `direction` is
`both`, `forward` for a street cars take only in the order of the points of
its line, or `backward` for one they take only against it. What it is for,
why a road comes whole and how two of them are joined are under "Roads
around a point".

`GET /v1/buildings/nearby` takes `lat`, `lon`, `radius` from 1 to 1000
metres, 300 when left out, `limit` from 1 to 1000, 20 when left out, and
`after`. It lists the buildings whose centre is within the radius, the
nearest first and, at the same distance, in the order of their ids, each
under `building`: its `id`, its `name` (empty for a building without one),
its `kind` in the words of OpenStreetMap (`yes` for most, of which the map
says no more, and `house`, `apartments`, `school` and many others), its
`levels` and its `height` in metres, each zero when the map does not say,
`at`, the centre it is found by, and `area`, its outline: one ring of
`[lon, lat]` pairs that ends where it starts. Beside the building, what
belongs to the question: `meters` from the point to that centre. What a
building is here, and which are left out, are under "Buildings around a
point".

`GET /v1/transit/stops/nearby` and `GET /v1/transit/lines/nearby` take `lat`,
`lon`, `radius` from 1 to 2000 metres, 200 when left out, `limit` and
`after`. A stop comes under `stop`, with `meters` beside it, nearest first; a
line is the item itself, in the order of the numbers of the lines. A line is
one direction of travel: a bus that goes and comes back is usually two.
`GET /v1/transit/connections` takes `from_lat`, `from_lon`, `to_lat`,
`to_lon` and the same `radius`, around each point, and lists the lines that
pass by both, each with `direction`: `forth` when the bus passes by the first
point and later by the second, `back` when it is the other way, `both` when
it does both or the map does not let them be told apart.

`GET /v1/transit/lines/path` takes `id`, the id of a line as the other
endpoints give it (`r2207095`), and gives the way the line takes, in
stretches: each with `meters` and a `line`. The way is the streets the
relation of the line lists, in its order, joined end to end. A line the map
has whole and in order is one stretch; each thing the map lacks adds one (a
street missing from the relation, streets out of order, a roundabout, which
is given whole). A line with no street on the map has no stretch, and a
line that does not exist is answered with 404.

`GET /v1/dataset` takes nothing and gives one item: the file the data came
from, when it was read, and how many nodes, ways, relations, places and bus
lines there are.

`GET /v1/metrics/requests` takes nothing and gives one item for each
endpoint, this one included, in the order of the table above, and a last
one, with no method and the path `/v1/`, for the requests that were for no
endpoint. An item names its `endpoint` (`method` and `path`) and says
`since` when it is counted, then three counts: `requests`, however they
ended; `clientErrors`, those answered with a status from 400 to 499 (the
request was wrong, or has no answer); `serverErrors`, those answered with
500 or more. Then how long the requests took, in whole microseconds, from
the moment one reached the endpoint until its answer was handed to the
connection: `medianMicroseconds`, `p95Microseconds` and `maxMicroseconds`.
Then how much went each way, bodies only: `bytesSent` and `bytesReceived`.
A request is counted when it has been answered, so the one that asks is not
in its own answer.

```json
{"endpoint": {"method": "GET", "path": "/v1/places/nearby"}, "since": "2026-11-18T15:26:38Z",
 "requests": 1204, "clientErrors": 3, "serverErrors": 0,
 "medianMicroseconds": 51, "p95Microseconds": 139, "maxMicroseconds": 391,
 "bytesSent": 3130400, "bytesReceived": 0}
```

The counting is package `metrics`. Every endpoint has its own counters, of a
number fixed when the server starts, 1.7 KB for each, and a request adds to
a few of them without waiting for a lock. The time is counted in classes:
every doubling, from a microsecond to 69 seconds, is cut in eight, and the
median and the 95th percentile are worked out from how many requests fell in
each class, so they are right to within an eighth of their value. The
longest time is kept as it was. Only totals are kept: nothing says who asked
or what was asked. They are in memory and start again with the program.

`GET /v1/metrics/day` takes nothing and gives one item for each quarter of
an hour of the clock, the oldest first: from the span the server started in
to the span going on, which has what came so far, and on a server up for
more than a day the last 96 of them, which are 24 hours. An item says
`from` and `until`, the instants the span began and ends, and then the same
eight measures an endpoint has in `/v1/metrics/requests`, of that span
alone. A span in which nothing was asked is there, with zeros.

```json
{"from": "2026-12-02T21:30:00Z", "until": "2026-12-02T21:45:00Z", "requests": 7, "clientErrors": 2,
 "serverErrors": 0, "medianMicroseconds": 86, "p95Microseconds": 1769, "maxMicroseconds": 1791,
 "bytesSent": 5319, "bytesReceived": 49}
```

A request is of the span it was answered in. All the endpoints are counted
together, and with them the requests under `/v1` that were for no endpoint.
The endpoints under `/v1/metrics` are left out, this one included: the page
that shows these numbers reads them without stopping, and left open it
would fill the whole day with itself.

This was an hour, minute by minute, at `/v1/metrics/minutes`, until what it
was wanted for turned out to be the day: who came, and when. That address
is no endpoint now.

The day is kept as 96 sets of the counters an endpoint has, one for each
quarter of an hour: 168 KB, whatever the traffic. A request adds to the set
of its span, without a lock, which costs it 12 ns (`BenchmarkSpansRecord`).
Nothing runs on the clock: the first request of a span finds that its place
still holds the same quarter of an hour of the day before, takes a lock,
empties it and goes on; the requests that arrive while it does wait for
that lock and find the place ready. A span nobody asked anything in costs
nothing; its place keeps what it held, marked with the span that was, and
whoever reads the day tells such a place as a span with no request. A
reading that finds a place being emptied under it tells that span, a day
old by then, as empty. The spans begin at the quarters of an hour of UTC,
which are quarters of an hour on the clock of every time zone in use.

How this was checked. The tests count by a clock they set: more than three
days of spans, a silence longer than a day, a place used again, forty
requests made to wait, all at once, for the place of their span, and six
thousand readings of the day, each made to meet the first request of a span
on another processor, to see that the oldest span is told whole or not at
all. Against a running server, 6,000 requests from 24 goroutines were
started four seconds before a quarter of an hour ended: 3,543 were counted
in that span and 2,457 in the next, and the two added up, to the unit, to
the requests, the errors and the bytes sent and received that the client
had counted. Of 27 deliberate mistakes put into this code, 23 made a test
fail at once and three got a test that does; the last one, a check that is
made twice, changes no answer. The charts were driven in headless Chrome
over a day made up for the purpose, so that every bar, line, scale and
reading could be compared with numbers that were known: 45 checks, at the
width of a desk and of a phone, with the pointer, the keys and a finger, on
a full day, on a server two hours old, on a day of silence and on a server
whose spans are of half an hour, which the page has to follow. Of 25
mistakes put into the script that draws them, 24 were caught at once, and
the last after the bars of what was sent had their height checked as those
of the requests have.

`GET /v1/metrics/pages` takes nothing and gives one item for each page of
the site, in the order of the site: the home page, the pages of the panel,
the game, and last the page that shows these counts. An item says the
`page`, by its address, `since` when it is counted, how many times it was
`opened`, when it was `lastOpened`, to the second, and how many times it was
`openedByRobots`.

```json
{"page": "/painel/rota/", "since": "2026-12-02T22:54:24Z", "opened": 2,
 "lastOpened": "2026-12-02T22:54:31Z", "openedByRobots": 0}
```

A page is opened each time the server sends it to a `GET`: nobody is told
apart, so the reader who loads it twice opened it twice, and so did whoever
looks after the site. What a page asks for by itself after that is no
opening, nor is asking whether a page is there (`HEAD`), nor an address
that only leads to one. The programs that fetch pages by themselves, and
say so in the name they send, are counted beside, by the rule package
`visits` has for them; one that says it is a browser is counted as one.
A page nobody opened has no `lastOpened` at all.

This is not the file of the visits, which tells days, marks and visitors to
who has its key and is turned off with `-no-visits`. These are two counts
and a moment for each page, in memory, 40 bytes a page, told to anybody,
kept with or without that file, and back at zero when the program starts.
Counting an opening costs under 10 ns (`BenchmarkPageOpen`).

How this was checked. The tests open pages at moments they choose, by
people and by programs, in order and out of it, from sixteen goroutines at
once, and twenty thousand times read a page while it is opened for the
first time, to see that it is never told as opened with no moment, nor
with a moment and not opened. The server is then asked for its pages as a
browser, as a crawler, as a command and as a program with no name, with
`GET`, `HEAD` and `POST`, at the addresses of the pages and at those that
lead to them. Of 27 deliberate mistakes put into this code, all made a
test fail; the first run of them never ended, because one mistake left
that reading waiting for an opening that was counted elsewhere, and the
test now ends when the opening does.

`GET /v1/metrics/storage` takes nothing and gives one item for each file of
the data folder that the server knows by its name: `file`, the name; `kind`,
what it is; `bytes`, its length. The kinds are `store` (the files of the
nodes, the ways and the relations: what was made of the extract), `index`
(the `near.*` files the searches look things up in), `map` (a `.pmtiles`
file, the tiles the map is drawn from) and `extract` (an `.osm.pbf` file,
what everything was built from). They come in that order, by name inside
each kind. Whatever else is in the folder, or in a folder inside it, is
added up in a last item of kind `other` with an empty `file`: the server has
no business telling the names of files it knows nothing of. A link to a file
counts as the file. The sizes are asked of the system at each request (42 µs
when the test folder of Monaco had 23 files; it has 24 now), and no file is
opened.

```json
{"file": "nodes.coord", "kind": "store", "bytes": 1440944}
```

`GET /v1/metrics/volume` takes nothing and gives one item for the volume the
data folder is on: `bytes`, its size, and `bytesFree`, how much of it a
program may still write to (what `df` calls available: the room kept for the
administrator is not in it). The system is asked with `statfs`, which the
standard library has for Linux, macOS and FreeBSD; on any other system the
list comes empty.

`GET /v1/metrics/process` takes nothing and gives one item: `since`, when the
program started; `goroutines`, how many exist now; `processors`, how many
may run the program at the same time; and two sizes of memory. `heapBytes`
is the room the objects of the program take, those in use and those the
collector has not taken back yet. `systemBytes` is all the Go runtime has
from the operating system and has not given back: the heap with its free
room, the stacks, and what the runtime itself needs. The data files are in
neither: the server reads them mapped in memory, and their pages belong to
the cache of the system, which takes them back whenever it needs the room.

`GET /v1/metrics/limits` takes nothing and gives one item for each limit of
use: `limit`, which is `questions` (one of a set: `map`, the questions about
the map, or `server`, those under `/v1/metrics`), `atOnce` and `perMinute`;
`since`, when the counting started; and `refused`, how many requests were
answered 429 since then. With no limit the list is empty. Only totals: it
does not say who was turned away, nor how many visitors there were.

### The limit of use

A site that answers anybody can be asked more than its machine was paid for.
So each visitor has a budget: 40 questions about the map at once, and 240
given back every minute, four a second, up to 40 again. A person using the
pages does not get near the end of it. The game asks one question every
three or four seconds, and the panel one for each press of a button. A
program asking as fast as it can spends the 40 in a moment and from then on
is answered four times a second, whatever it sends.

The request beyond the budget is answered at once, before it reaches its
endpoint:

```
HTTP/1.1 429 Too Many Requests
Retry-After: 1

{"meta":{"error":{"code":"too_many_requests","message":"too many requests from this address in a short time: 40 may be made at once and 240 more every minute; ask again in 1 s"}},"data":[]}
```

`Retry-After` is in whole seconds, rounded up: asking again after them is
never too early. The body has the form of every other answer, so a client
reads it with the structure it already has. Nothing of the request is read,
and it is counted in neither `/v1/metrics/requests` nor
`/v1/metrics/day`, which tell what the endpoints answered: only
`/v1/metrics/limits` counts it. Turning a request away costs a look in a
table, 76 ns on the machine this was written on.

- **A visitor is an address.** An IPv4 address is one visitor. An IPv6
  network hands each of its users a /64, so the /64 is the visitor, or one
  machine would have as many budgets as it wished.
- **What is limited is what is asked under `/v1`.** The pages, their files
  and the map are files read from the disk and have no limit. The questions
  about the server, under `/v1/metrics`, have a budget of their own, 40 at
  once and 600 a minute: the page of the observability asks them by itself
  every few seconds, and taken out of the budget of the map it would be
  spending what its visitor has to ask the map with.
- **The memory it takes has a top.** The table follows 4 096 visitors at
  once, about 400 KB when full. An address is kept only while its budget is
  not whole, and is forgotten within a minute of being whole again; it is
  never written to the disk and no endpoint tells it. With the table full
  of visitors who all asked in the last seconds, one more is turned away
  for a second: letting it pass unseen would be no limit at all.
- **The numbers are flags.** `-limit-at-once` and `-limit-per-minute`; with
  either at 0 the server has no limit, says so as it starts, and
  `/v1/metrics/limits` answers an empty list. Package `limit` knows nothing
  of HTTP and is 170 lines: a budget, a table, and what an address is.

How it was checked. The tests of package `limit` bring their own clock:
budgets, waits to the nanosecond, a table that is full, the forgetting. Those
of the API ask a town through a limited site as two visitors, as an IPv6
network and as the one beside it, and read what was counted. In a browser,
the suite of the page of the observability asks the real server until it is
turned away, then a hundred times more, and reads the figures on the page.
Another opens the panel and the game on a server with a budget of two, to
see what a visitor sees: the panel shows the 429 as it shows any answer; the
game says it is trying again and starts when it is answered. The suites of
the panel and of the game, which use the pages far faster than a person
does, ran against the limit the server has when it is told nothing and were
not turned away once. Of 71 deliberate mistakes put into the code, 67 made a
test fail at once; the four that did not each got a test that does. What was
not run: the server in a container, where the address it sees is up to
Docker, and visitors over IPv6 on a real network.
That is why a server over gigabytes of data shows a few megabytes here. The
numbers are read from `runtime/metrics`, which does not stop the program.

```json
{"bytes": 270553174016, "bytesFree": 24043057152}
{"since": "2026-11-18T18:12:47Z", "goroutines": 5, "processors": 2, "heapBytes": 1213440, "systemBytes": 8273920}
```

Around each endpoint goes a function that notes the status and the size of
what is written (`measured`, in package `api`); the request reaches the
endpoint as it came. On the endpoint that answers fastest, the list of
categories, which takes 3.1 µs on a cloud machine, the counting adds 0.16 µs
(the mean of ten runs of `BenchmarkMeasured`) and one allocation of 48 bytes
to the sixteen the answer already makes. Counting it in its quarter of an
hour of the day as well adds 12 ns more and no allocation.

The answers are not compressed yet, and nothing limits how often a client may
ask. The two endpoints from before this form, `/api/answer` and `/api/facts`,
are gone: what they answered is asked of the endpoints above, one question
each.

## The site

Command `geoserver` serves the whole site, in Portuguese: a home page at `/`,
the pages of the panel, under `/painel/`, the page of what the endpoints
answered, at `/observabilidade/`, and a driving game, at `/jogo/`.

The home page (`cmd/geoserver/home.html`) is about who made the site, and
the site is what he shows: it opens with what he does, what he is looking
for, where he led and where he worked last, and the ways to his profile
and to the code of this site, and nothing about maps. The page is long,
eight windows on a desk and twelve on a phone, so the strip at its top,
with his name and a link to each of its four sections, stays in sight while
the page runs under it: it marks the section being read, and its last link,
the way to reach him, is a button. On a phone the name goes up with the
page and the links stay, in one line. This is of the home page alone, a
class in `site.css` and a few lines of its script; the other pages keep the
strip above, as it was. Then come the
demonstrations, those that are ready and the one that is not, in two areas:
the maps, and what the server tells about itself. Its texts are in that
file, to be edited by hand. One part of the
area of the maps is not: under a few lines on why the site has no database
and on how the server finds things without one (the files mapped in memory,
the grid of cells, Dijkstra on travel time: what this file says at length,
in five lines, with the address of this repository),
the page asks the server, as it loads, what it holds (`GET /v1/dataset`)
and three real questions about what is around the Mercado Público of Porto
Alegre (cash machines and banks, bus stops, bus lines), and writes the
answers and the time the server says they took. Under it a note says why
Porto Alegre: the map of the South is smaller than the country's, and
fits a small and cheap machine. After the demonstrations comes the
experience: the technologies by name, then four problems he solved, each
with a name, the place and what was done, as he tells them and with no
figure, since none was measured, and then where the work was done,
from the most recent, each place with when, what he was there, where, and
a line or two of what he did, as his profile at LinkedIn tells it and in
Portuguese. The profile also has a telephone and an address of e-mail,
which the page does not: a test holds it to that. The
table of measurements further down is not filled in by the server: it is of
the whole of Brazil, measured once, on the machine and the day the page
names. Without an answer the page says less, and no number that was not
measured.

The look is in `cmd/geoserver/assets/site.css`, shared by every page: one
typeface, Archivo, in three widths (wide for what names the page, regular for
what is read, a little narrow for figures), and the colours of a nautical
chart. The typeface is bundled, cut down to the Latin letters, 81 kB; nothing
on any page comes from another machine, except the map when there is no file
of tiles.

The panel is one file, `cmd/geoserver/panel.html`, served at more than one
address. Each demonstration of the home page is a page of its own, with the
endpoints it needs and nothing else (the one of the strip, `/painel/faixa/`,
is at its address and out of the list of the home page for now): `/painel/pontos-de-interesse/` shows
`/v1/places/nearby`, `/painel/rota/` shows `/v1/routes` and `/painel/faixa/`
shows `/v1/corridors`. `/painel/na-rota/` asks two: the route between two
points, from `/v1/routes`, and then what is along its line, from
`/v1/places/along`. `/painel/ruas/` shows `/v1/streets/search`: the box of
the search is the part of the map in sight when the request is sent, written
by the page in four fields nobody types in; the continuation of a list keeps
the box it started with, and an address that was kept opens the map on its
box and asks with it as it is. A click on a street brings its stretches into
sight. `/painel/malha/` shows `/v1/roads/nearby`: the roads around the point
are drawn on the map, each whole, and it opens asking for a hundred of them,
so that the net of streets shows. `/painel/construcoes/` shows
`/v1/buildings/nearby`: each building is drawn by its outline, with a dot at
its centre, and the page opens asking for the hundred nearest within 150 m.
The page of the roads is at its address and in no list of the home page: it
is the test page of an endpoint made for the driving game. The page of the
buildings, made for the game as well, is listed, right above the game. `/painel/paradas/` shows `/v1/transit/stops/nearby` and
goes on from its answer: a click on a stop, in the list or on the map, asks
`/v1/transit/lines/nearby` for the lines within 50 m of it and lists them
over the middle of the map, and a click on one of those lines closes the
list, asks `/v1/transit/lines/path` and draws the way the line takes, with
its number and name at the top of the map. `/painel/onibus/` shows
`/v1/transit/connections`, the bus lines that link two points: they are
listed over the middle of the map every time the answer comes, a click on
one closes the list and draws its way in the same manner, and the list opens
again from beside the name of the line.
At `/painel/`, which no page links to, it shows the nine
endpoints that came first, with a list to choose from; the search of streets
and the roads around a point have only their own pages. What each address shows is a table at
the top of the script; the server knows the same addresses (`panelPages`),
and a test keeps the two lists equal.

The panel is the tool for whoever writes against
the API. It lists the endpoints; for the one chosen it shows a form with its
parameters, sends the request, and shows the status, the time the server
took, the time of the round trip, the size of the answer, the answer as rows
and on the map, and the text that came back. A field left empty is left out
of the request, and anything can be typed in a field, so what the server
refuses can be seen too: the parameter it names is marked in the form. When
an answer says the list goes on, a link asks for the rest. The address of the
page keeps the request, so a test can be kept or sent to someone, and the
text of the answer can be copied as it came. The points of a question are
markers on the map: a click on the map sets one, and each can be dragged.
When a question has two points, two buttons say which of them the click
sets. A
question about a line starts with the line of the route the form of "Rota"
describes; its request is shown with its body and copied as a `curl`
command, and a box says whether the area of the search is asked for too, and
drawn around the line.

The panel knows the form every answer has and nothing about any endpoint. An
endpoint is added to it by describing its parameters in a table at the top of
the script; the answer is drawn from what the form says: a name or a label, a
category, the measures by the names of their keys, a dot on the map for
whatever says where it is under `at`, a line on the map for a list of pairs
of numbers, an edge for a list of such lists, and the same rows again for a
list of things inside a thing (the streets of a route).

The page at `/observabilidade/` (`cmd/geoserver/observability.html`) begins
with the pages that were opened, from `/v1/metrics/pages`, asked again every
five seconds: a line for each page of the site, by the name it has there
and leading to it, with how many times it was opened and when last, as
"hoje", "ontem" or a date, and the total. That is first because it is how
whoever is not a programmer thinks of a site: by its pages, not by its
endpoints. The page itself is not a line of that table, nor in its total:
whoever looks after the site leaves it open, and it says apart how many
times it was opened. What the robots fetched is one more figure, apart
too. The lines are made again only when what they say changed, for a link
under the pointer not to be taken away at every reading. In headless
Chrome, on a server just started, pages were opened as a person's browser
and as three programs, and asked for in the ways that are no opening, and
the table compared with what was done; then the answer was made up, with
pages opened the day before and the week before and one the page has no
name for. Of 21 deliberate mistakes put into the script that shows the
table, 20 made a check fail at once, and one stopped the suite instead,
which now says it as a check that failed.

Then it shows
what `/v1/metrics/requests` answers and asks again every two seconds, while
it is in sight and not paused: the totals at the top, then a table with a
row for each question about the map. What the page itself asks, a request
or two every second while it is open, is in a second table under that one,
folded until asked for, with a total of its own, and in none of the totals
of the site: left open for a day, the page changes no number that tells
whether the site is being used. Of 10 deliberate mistakes put into the
script that keeps the two apart, 9 made a check fail in headless Chrome at
once, and the tenth after the answer made up for the check was given a
request of the page that was refused. Each row is of one endpoint (requests,
those refused, those the server failed, the median, the 95th percentile and
the longest time in milliseconds, and the bytes sent and received); then
come the request and the text that came back.

A row is called by the name its question has on the site, with the address
under the name, smaller: a visitor knows the demonstrations by their names,
not by their addresses. For a question that a page of the panel shows by
itself, the name is the title of that page and leads to it; for what the
page itself asks, it is the heading of the part that shows it. A question
the server has and the page has no name for is still shown, by its address
alone. A test keeps the names those the panel gives its pages, and fails
when the server has a question with no name here. Of 13 deliberate mistakes
put into the names and into how they are laid out, at a desk and on a
phone, all 13 made a check fail, in the Go tests or in headless Chrome.
Where the window is too narrow for the table, each endpoint is a block with
its figures under its name, each figure with the name of its column. When
the server does not answer the page says so and keeps the numbers of the
last reading. Under that comes the room the data takes on the disk, from
`/v1/metrics/storage`, asked again every half minute: a row for each file
with what it is, its size and the part of the whole it is, as a figure and
as a bar, and again the request and the text that came back; with it, from
`/v1/metrics/volume`, the room that is left on that disk. Then comes what
the program holds of the machine, from `/v1/metrics/process`, asked every
two seconds: since when it runs, its memory, its goroutines and the
processors it may use. Last, the limit of use, from `/v1/metrics/limits`,
asked every five seconds: how much one visitor may ask of the map and of the
server, how many requests each limit turned away, and since when; or the
sentence that the server was started with none.

Between the table and the disk come the last 24 hours, from
`/v1/metrics/day`: three small charts over the same 96 quarters of an hour,
drawn by the page itself as SVG, with no library. The requests of each span
are a bar, with the part that ended in error as its lower part, in red; the
median and the 95th percentile of the times are two lines, broken where a
span had no request; the bytes sent are bars again. They are three charts
and not one because each measure has a scale of its own, and two scales on
one chart invent a relation between them. Each scale is ruled at round
values and written in the unit that suits its largest value. Under the
charts the times are of whole hours, three apart, or six on a phone, on the
clock of whoever reads, and a dashed line stands where midnight was. The
span going on is paler, and on a server up for less than a day the spans
before it started are shaded. The pointer, a finger, or the arrow keys with
the charts in focus put a mark on the same span of the three charts and
tell that span beside it: when it began and ended, with "ontem" before
those of the day before, and every value. The same numbers are under the
charts as a table, folded until asked for, for whoever cannot use a chart.
How long a span is, the page takes from the answer. The two colours that
tell series apart, and the red beside them, were checked with a tool for
people who see colours differently and against the background of the page;
the teal of the site itself failed one of those checks by a little, so the
charts use one a shade more vivid.

The day is asked for when the page opens, every half minute after that, and
at once when the page comes back into sight: a span is a quarter of an
hour, and the answer is the whole day, 21 kB of it, which a page left open
is not to be sent every few seconds. The page itself is not in the charts,
however long it stays open, since what it asks is under `/v1/metrics`;
above them it is told apart, in the table of what the page itself asks.

The page has no map and shares nothing with the
panel but the stylesheet. Of the pages only the openings are counted, not
how long they took nor what they weigh, and the files under `/assets/` and
the tiles of the map are not counted at all: those measures are of the
endpoints under `/v1`.

### Over HTTPS

Given a certificate and its key, the server serves the site over HTTPS
itself. No other program stands in front of it: the site goes on being one
program, and the address of each visitor goes on being the one of the
connection, which is what the limit of use and the count of visits go by.

```
go run ./cmd/geoserver -data data/geo -tls-cert cert.pem -tls-key key.pem
```

The site is then at `https://localhost:8443`, and `http://localhost:8080`
has nothing of it: only the way to the other address. To try it on one's own
machine, a certificate that signs itself will do. The browser warns about
it, since nobody it knows signed it; `curl` is told to trust it:

```
openssl req -x509 -newkey rsa:2048 -nodes -days 30 -keyout key.pem -out cert.pem \
  -subj /CN=localhost -addext 'subjectAltName=DNS:localhost,IP:127.0.0.1'
curl --cacert cert.pem https://localhost:8443/v1/dataset
```

- **`-tls-cert` and `-tls-key`** name two files in PEM: the certificate,
  followed by the ones that sign it, and its key. They are what Let's
  Encrypt calls `fullchain.pem` and `privkey.pem`. One without the other is
  an error.
- **`-https-addr`** is the address to listen on for HTTPS, `localhost:8443`
  when not told. `-addr` stays what it was, and is now the address without
  HTTPS. On a machine of the internet the two are `:443` and `:80`, or two
  ports of a container published as those.
- **`-site`** is the one address the site is seen at, as
  `https://example.com`: the scheme, the name, a port when it is not 443,
  and nothing else. It is how the server knows what to answer when the
  ports it listens on are not the ones the visitors see, as in a container.
- **The address without HTTPS answers with a way, never with a page.** With
  `-site`: the same path and question at that address, with status 308,
  which tells browsers and search engines that it is so for good. Without
  it: the same name the visitor came by, at the port of HTTPS, with status
  307, which says nothing about tomorrow. A browser keeps a 308 for as long
  as it likes, and a machine that tries HTTPS today serves
  `http://localhost:8080` again tomorrow. Both keep the method of the
  request. The key of the visits, sent without HTTPS, is answered like
  anything else: with the way.
- **One address.** With `-site`, whoever comes over HTTPS by another name
  the machine answers at, such as the one with `www` or its number, is sent
  to the same page at the address of the site. Without it the site answers
  by any name.
- **Checked before anything else.** The certificate has to go with its key,
  be good at this moment and, with `-site`, be for the name of the site.
  When it is not, the program says which of the three and ends, before
  taking an address or touching the data folder. `-tiles-online` has to be
  over HTTPS too: a browser does not let a page that came over HTTPS fetch
  what does not.
- **HTTP/2 comes with it**, for the browsers that speak it, and nothing
  older than TLS 1.2 is answered.
- **While the server sets itself up** the same holds: the page of the setup
  is over HTTPS, and the other address only sends to it.

What it does not do. It does not fetch the certificate: the protocol for
that is not in the standard library of Go, which is all this project uses,
so a tool made for it does, and hands over the two files. It reads them
once, as it starts: a new certificate is taken by starting the server again.
And it does not send `Strict-Transport-Security`, the header that makes a
browser refuse the site without HTTPS for months: that is for when the site
has been up over HTTPS for a while, and it cannot be taken back.

How it was checked. The tests make certificates of their own and start the
program as it starts: they visit the site over HTTPS in HTTP/2 and in
HTTP/1.1, see TLS 1.1 refused and a visitor who does not know the
certificate kept out, follow the way from the address without HTTPS and from
the other name, ask one question too many to see the limit of use count by
visitor as before, read the visits with the key, and watch a server fill its
folder with the page of the setup over HTTPS. What the program refuses is
tried one by one: a certificate without its key, the key of another, a
certificate that ended or has not started, a site it is not for, an address
for HTTPS that is taken. A script (not in the repository) does the same to
the program itself with `curl` and `openssl`, with a certificate signed in
three steps, as Let's Encrypt signs, and with one that signs itself with an
RSA key: 56 checks. The suites that drive the pages in headless Chrome (the
home page, the panel, the page of what was answered, the game: 418 checks)
were run against a server over HTTPS, the map drawn from the file of tiles,
piece by piece, in HTTP/2. Of 69 deliberate mistakes put into the code, 68
made a test fail at once; the one that did not, HTTPS listened for at the
address meant for the other, got a test that does. Four more, one for each
flag, were put into the program as built, and the script caught the four.
What was not run: a certificate of Let's Encrypt, a real name and a browser
other than Chrome. The server over HTTPS in a container is part of what
"On AWS" tells.

### The visits

Who made a site wants to know whether anybody comes, and by which of the
links that were sent out. The server counts it, and tells nobody but its
owner: nothing of it is on any page, and no endpoint has it.

A visit is a page sent: the home page, a page of the panel, the game, the
page of what was answered. What a page asks for by itself is not one, nor is
an address that has no page. For each day the server keeps how many pages
were opened and by how many visitors, under the mark each visitor arrived
with. The mark is what a link carries for this: `/?de=vaga-x` in an
application, `/?de=linkedin` in a profile. Up to 32 letters, digits, `-` and
`_`; capitals are made small, and anything else is no mark. A visitor that
arrives with a mark keeps it for the day on every page, though the addresses
of those pages have none; one that came with none and later follows a link
with a mark is a visitor of the mark from then on.

```
day,from,pages,visitors
2026-11-23,,12,5
2026-11-23,vaga-x,7,2
2026-11-23,(robots),40,6
```

That is `visits.csv`, in the data folder: a line for each day and mark, the
visits with no mark under nothing, and the programs that fetch pages by
themselves apart, under `(robots)`. They are known by the name they send:
the ones that read the web, the ones that fetch a link to show it before it
is followed (LinkedIn and WhatsApp do, and would otherwise be the first
visit of every link sent), `curl` and its kind. A mark beyond the hundred a
day keeps is counted under `(others)`.

- **No address is kept.** A visitor is an address, as for the limit of use,
  and the address is turned into a number with a key that is drawn when the
  day starts, lives only in the memory of the program and is thrown away
  when the day ends. Nothing that is written says who came, and the numbers
  of one day say nothing on the next. No cookie, no script in the page, no
  other service. The price: a server started again in the middle of a day
  does not know its visitors of that day any more, and one that comes back
  is counted again.
- **A day is a day in Brasília**, three hours behind UTC all year, whatever
  the clock of the machine.
- **The file is written ten seconds after a page is counted**, once for all
  the pages of those seconds, and as the server stops. It is written whole,
  to `visits.csv.new`, which then takes its place: whoever reads it never
  finds half of it. The days that are over are copied, never written again,
  and kept to the byte, with whatever was put in them by hand. Taken away
  while the server runs, the file starts again from the day going on. One
  that cannot be read when the server starts is left as it is: the site
  goes up, says so, and counts nothing.
- **From another machine, with a key.** Started with `VISITS_KEY` in its
  environment, at least 16 characters, the server sends the same text at
  `/visitas.csv` to whoever sends `Authorization: Bearer` and the key. To
  anybody else, and asked in any other way, that address is one that does
  not exist: the same answer, to the byte and to the header, as for any
  other. With no key the counts are in the file and nowhere else. The key
  is read from the environment and not from the command line, where every
  user of the machine could see it.
- **The public pages do not give it away.** `/v1/metrics/storage` leaves
  the file out of the room the data takes, since a size that grows is a
  count; the pages are in no count of `/v1/metrics/requests`.
- **It takes little.** A day with 20 000 visitors and a hundred marks takes
  600 KB of memory; beyond that many visitors the pages go on being counted
  and the visitors do not. Counting a page is a look in a table.

`-no-visits` turns it off. Package `visits` knows nothing of HTTP: it is
given an address, whether it is a program, a mark and a moment.

How it was checked. The tests of the package count pages at moments they
choose and compare the file to the byte: marks that stay and marks that come
later, programs, the turn of the day by the clock of Brasília, a server
started again, files that are not as they should be, one that cannot be
written and one taken away. Those of the server open every kind of page as
a browser, as LinkedIn and as `curl`, ask for what is not a page, and
compare what `/visitas.csv` answers without the key, with a wrong one and to
other ways of asking, header by header, with the answer of an address that
does not exist. A script starts the program itself, with the key in the
environment, with none and with `-no-visits`, and waits for the file. Of 72
deliberate mistakes put into the code, 69 made a test fail at once; the
three that did not each got a test that does. What was not run: real
visitors, the container, and the scripts of AWS, which do not hand the key
to the server yet.

### The driving game

The page at `/jogo/` (`cmd/geoserver/game.html`) is a driving game in the
manner of the arcades of 1986: a car seen from behind, on a road painted row
by row. The road is not a track drawn for the game. It is made, as the car
goes, of the streets of the map around it, and the map is in a corner of the
picture with the car on it. It works wherever the server has streets. The
home page lists it as a demonstration that is being made. What is there: the
space bar, or a finger held on the picture, is the accelerator, and letting
go brakes; at a crossing the car goes straight on, unless it was asked to
take another way out; at a dead end it turns around. Over the picture,
plates in the green of the signs of a road tell the ways out of the next
crossing, from the leftmost to the rightmost, each with an arrow turned the
way the street leaves and the name of the street, and the one the car will
take is the light one. The arrows of the keyboard to the left and to the
right move that choice, and the arrow up takes it back; under the picture
the same controls are three buttons, for a finger. And the map in the
corner, opened, takes the game to any other place the server has streets
for.

For its roads the page asks one endpoint, `GET /v1/roads/nearby`: every road within 600 m
of the car (`limit=1000`, and the rest of the list when it goes on), again
each time the car is 300 m from the point of the last answer. Within the
circle of an answer every road is there, so every crossing is known in full;
the car is never more than 300 m and the time of a request from that point,
and the road is drawn 240 m ahead. It never shows a crossing it does not
know all of: where the roads are not known yet the way ahead stops, the car
slows down to stop there, and goes on when the answer comes. With no answer
the question is asked again every two seconds, and the car keeps to the
roads it has.

The script has two parts. The first, between the lines `// world:start` and
`// world:end`, is the world of the game and touches nothing of the page:
the roads of an answer joined into a net by the positions of their points
(the rule of the router, see "Roads around a point"), and a car that goes
along them. Where the car comes to the end of a piece of road it takes, of
the ways out, the one that turns least; of two that turn as much, the one to
the right. A street against its direction counts as half a radian more of
turn: it is passed over for another that turns a little more, and taken
otherwise, with a warning on the picture. With no way out but the way it
came by, the car turns around. A road that goes around in up to 250 m is
crossed as a roundabout: the car leaves it by the way out that points
nearest to where it was pointing as it came in. And a car that comes back to
a crossing leaves it by another way than the last time, so that it does not
go around a block forever with nobody choosing for it: it remembers its last
24 crossings.

Whoever drives chooses at the crossing of the plates, the next one ahead
that has more than one way out: one way out further to the left, or to the
right, of the one the car is to take, and the arrow up for the one it would
take by itself. What is asked for is for that crossing and no other. Where
there is no way out further on that side, nothing changes, and nothing is
kept for a crossing further on: a choice that showed on no plate and came
true three streets later was a surprise, and it left a light blinking with
nothing to turn into. A crossing too near is not changed either: nearer than
the car needs to stop, or than 15 m, the car is already turning into it. The
plates of the other ways out fade then, to say there is no choosing them any
more. At a roundabout the ways out are those of the ring, the way back by
the street the car came by among them, and the choice is made as the car
comes in. Each time the choice changes, the way ahead is found again from
that crossing on, and the picture follows.

The light that blinks says what the car is about to do, not what was asked:
it is that of the side the car turns to at the crossing of the plates. It
starts when whoever drives chooses a way out that turns, however far the
crossing is, and, where the car turns by itself, as at the end of a street,
80 m before the crossing. It goes on through the bend, which ends 12 m after
the corner, and stops. A way out that leaves within 23 degrees of straight
ahead is no turn, and lights nothing.

The car is painted in five ways: straight, leaning in a gentle bend, with
its roof a little to the outside, and, in a sharp one, turned: seen a little
from the side it turns to, with that side and its two wheels showing. Which
one goes by how fast the car is turning, in radians a second, which is the
bend of the road at the car times its speed: more than 0.12 it leans, more
than 0.3 it is turned, and each picture stays until the turning is well
under what brought it, so that it does not flicker. At the corner of two
streets, taken at the 25 km/h the car slows down to, it is turned for the
whole bend. The light that blinks is painted where each picture has the
light of that side.

The position of the car is exact: a point of a street of the map, which is
what the map in the corner shows and what the address of the page keeps
(`#lat=…&lon=…`, so that the page loaded again goes on from there, and an
address typed by hand starts the game at that point; with none it starts at
the Mercado Público). The picture is not exact, and does not try to be. The
heading of the road at a point is the mean of the headings of the way from
12 m before it to 12 m after: a square corner becomes a bend 24 m long, and
turning around at a dead end, a hairpin. Each row of the picture under the
horizon shows the ground at one distance ahead, as the machines of that time
painted it: the road is a strip on that row, wider the nearer it is, moved to
the side by how much the way has turned up to there. The width of a street
is taken from its kind (the map does not say it), and the car slows down by
itself for a bend, as much as the bend is tight.

A turn has to last long enough to be seen. The car takes a bend under two
limits. One is the pull to the side, 9 m/s², which is what counts in the
bends of an avenue. The other is how fast it turns, 0.45 radians a second,
which is what counts at the corner of two streets: the 24 m of that bend
are driven at 25 km/h and take three seconds and a half, where the pull to
the side alone let the car through at 42 km/h in two. No bend makes it go
slower than 18 km/h, which is how it turns around at a dead end. The piece
of the bend the car is in counts as well as those ahead: the car holds that
speed through the bend, and does not gain a little between one measure of
the way and the next.

Along the outside of every sharp bend stand boards with an arrow, as on the
roads of the arcades: yellow, 1.6 m wide, one every 6 m of the way, at fixed
places of it, wherever the way turns more than 0.03 radians a metre, which a
corner of 41 degrees or more does and the bends of an avenue do not. The
arrow points to the side the way turns to. At a crossing the outside of the
bend is where the streets not taken leave, and the boards stand across their
mouths: they are there to say where the car goes, not where a board could
be. They go by the way the car is to take, so they change sides when another
way out is chosen. A board is painted from 140 m, where it is two points
tall, and fades in its last metres, as a lamp does.

A crossing is painted so that it reads as one. A street that leaves is
painted across the side it leaves by: its asphalt, as wide as its kind, with
a sidewalk and a kerb of its own along each edge. Before the crossing there
is a crosswalk across the road, and inside it the lines of the road stop.
The side a street is on is the side of the way the car takes: where the car
turns left, the street it leaves goes on at its right, and so does the
street that left to the right, so that a turn looks like leaving a street
for another and not like a bend of the same one. When the car comes onto a
street of another name, the name over the picture is lit for a moment. What
the picture does not have is what the game does not know: the map also draws
streets for people on foot, and the other side of an avenue with two
carriageways is another road, with its own side streets. On the map in the
corner, the streets the game has, which are those a car may use, are painted
in a colour a little apart from the others, under the names: they are the
lines of the last answer of the server. That map turns with the car: the way
the car goes is up, so that a street to the left on the map is to the left in
the picture, and a needle in its corner shows where the north went. With the
north up it would be right, and read as wrong: a car going east and turning
left has its arrow pointing right on such a map while the picture turns
left. Opened to choose a place, the map has the north up, as maps have, and
the arrow shows where the car was going. The sky is painted once,
all the way around, with the sun low in the west: the part of it in the
picture is the part the car is facing.

The buildings beside the road are those of the map. The page asks
`GET /v1/buildings/nearby` for the nearest thousand within 320 m of the car,
again each time the car is 120 m from where it last asked, and keeps what it
has been given. They are scenery: with no answer the game goes on without
them and asks again five seconds later, and an answer that arrives with the
car stopped is painted at once. The world of the game puts each building
beside the way of the car: for each point of the outline, how far along the
way the nearest point of the way is, and how far to its side. That is the
same bending the road is painted with, so a building keeps to its side of
the street through a bend, and a building inside a corner goes around the
corner with the way. A building stands on the side its middle is on, and no
wall is nearer to the road than the sidewalk and 80 cm more: one that the
way cuts a corner of is pushed back to that line, and one whose middle is on
the road itself, a roof over the street or a passage under a block, is left
out. Buildings more than 70 m from the way are not drawn.

Each wall is painted from the ground up, the far ones first, and those seen
from behind are left out. A wall along the road is painted in parts of 6 m,
each moved to the side as the road is at its distance. The outline is the
one the map draws. The height is the one the map gives, or three metres for
each floor it counts; where it says neither, which is most often, the game
chooses: one floor or two for a house, four to twelve for a block of flats,
seven to eleven metres for a hall or a church, three for a shed, and for
what the map only calls a building, by the ground it covers. The choice
within a kind, the colour, one of eight, and whether the windows are lit are
made of the id of the building: it looks the same every time. A wall that
faces west, where the sun is, is the lightest, and one that faces east the
darkest. Each floor has a band of windows where the wall is near enough to
tell them apart. In the last 30 m of what is drawn the walls come out of the
air little by little, so that a building does not appear all at once.

The game is taken to another place by the map. A click on the map in the
corner opens it to the size of the picture, where it can be dragged and
zoomed, and the game waits: nothing moves and nothing is painted. A pin
stands in the middle of the open map. "Dirigir aqui" asks for the roads
around that point and puts the car on the nearest of them, stopped, or on
the nearest road up to 2 km away, as when the game starts; the flat sheet
the streets are measured on is laid again there, and the address of the page
is of the new place. "Voltar", or the Esc key, closes the map with the game
as it was. While the map is open, the streets painted on it are those a car
may use around its middle, asked of the server each time the map stops: as
far as its corners, and no further than 2 km, the most the endpoint answers
for. Further out than zoom 13 none are asked for, and the map says to come
nearer. An answer to a question asked before the game was taken elsewhere is
thrown away when it comes. Outside the area the server has tiles for, the
map is empty unless the server was given an address to ask tiles of
(`-tiles-online`): the streets painted on it are then all there is to see.

The second part of the script is the page: the questions to the server, the
accelerator, the painting, and the map, which is drawn as in the panel (the
same style and tiles) and moved a dozen times a second. The picture is 400
by 225 points, shown enlarged with every point a square; painting it is
some 130 rows of a few rectangles each, and the browser used in the tests,
which has no screen and no graphics card, paints it 60 times a second. A
picture that would be the same as the last one is not painted: a car that is
stopped costs the machine nothing.

The world is tried apart from the page, by a script kept out of the
repository that takes that part out of the file and runs it on streets drawn
for each case (a crossing, a street that ends at another, one street after
another, a street against its direction, a roundabout from each side, a ring
drawn as two roads, a dead end, roads not known yet, the ways out asked for
to each side, too near and too many, and a town drawn at random, where what
the car sees ahead has to be what it then drives): 78 checks, which found
each of 43 mistakes planted in that part one at a time. The
page is driven in a browser: over the Monaco extract, where each place the
car said it was at was asked of the server and found on the road it named,
within a metre; and through a town made up for the test, given to the page
in place of the answers of the server, with a square corner, a street that
ends at an avenue, a street against its direction and a dead end, a server
that stops answering and one that takes long, the plates, the arrows, the
buttons, the light that blinks, the crossing as it is painted, the streets
painted on the map, and the map opened to take the game elsewhere: 97
checks, which found each of the 55 mistakes planted in the page one at a
time, as it grew. What was not tried: a browser
other than Chrome, a real phone, and the streets of Porto Alegre, which the
machine the tests run on does not have.

The pages and everything under `/assets/` are compiled into the program. The
pages are never kept by the browser. Each file under `/assets/` goes out with
a tag made of its content and the instruction to ask every time whether the
copy is still good: after a new version of the program the browser has the
new stylesheet at once, and a file that did not change is not sent again.

### The map without the internet

Everything the page needs to draw a map is compiled into the program (folder
`cmd/geoserver/assets`, with the origin and licence of each piece in its
`NOTICE.md`): MapLibre GL JS, the Protomaps "light" style with labels in
Portuguese, its icons, and Noto Sans in the ranges of Latin letters. What is
not compiled in is the map itself, the tiles, because they are tens of
megabytes for one city. They are a file, cut out of the daily build of the
Protomaps basemap, which is made from OpenStreetMap. `geosetup` fetches it
when there is none, and command `geotiles` fetches it again, newer or of
another region:

```sh
go run ./cmd/geotiles -data data/geo                 # Porto Alegre and the cities around it, from the newest build
go run ./cmd/geotiles -data data/geo -bbox -46.83,-23.80,-46.36,-23.35   # another region: west,south,east,north
```

The cutting is done by `go-pmtiles`, the tool of the Protomaps project. When
it is not found, in the PATH or where `go install` leaves programs, it is
installed with `go install github.com/protomaps/go-pmtiles@latest`, which
takes a minute or two, once. `geotiles` asks which is the newest build of
the last days, has `go-pmtiles`
read from it only the parts the region needs, and leaves the result as
`data/geo/map.pmtiles`; the file gets that name only when it is complete, so
a download that fails leaves the previous map in place. The box of Recife,
the default until November 2026, was 1,786 tiles in 17 MB, fetched in 35 s
on a home connection; the box of Porto Alegre has about the same area and
has not been fetched for real yet. The map is that region and nothing else:
outside it the page shows a blank background when looked at closely, while
the answers keep coming for all that the extract holds (`-tiles-online`,
below, fills that background from the internet).

With `map.pmtiles` in the data folder (or `-tiles` naming another file),
`geoserver` serves the tiles itself, the page reads them a few thousand bytes
at a time, and nothing is asked of any other machine. Without the file the
map is drawn from OpenFreeMap, which needs the internet; the library and the
rest are local either way. The program says which of the two it is doing
when it starts.

`-tiles-online` names tiles on the internet for the parts of the map the file
does not cover, as an address with `{z}`, `{x}` and `{y}` where the numbers
of a tile go:

    go run ./cmd/geoserver -data data/geo -tiles-online 'https://api.protomaps.com/tiles/v4/{z}/{x}/{y}.mvt?key=YOUR_KEY'

Where the file has no tile, the page asks that address for it. Nothing is
kept on the server and nothing passes through it: the tile goes from there
to the browser. The tiles have to be of the kind the file has, or the style
does not know how to draw them. For a file cut from a Protomaps build that is
the Protomaps API, which asks for a key, free for non-commercial use when
this was written (November 2026). The key is in the page, for anyone to read:
in the account at Protomaps it can be limited to the address of the site.
With this option the page is no longer silent outside the region of the
file: there, the browser of whoever is looking asks another machine for
tiles. When that machine says no (a wrong key, a limit that was passed), that
part of the map stays empty, as it is without the option. Without a file of
tiles the option does nothing.

The tiles are served at an address that carries the date and size of the
file, `/tiles/<version>/map.pmtiles`, which the page learns from the style
every time it loads. A map that takes the place of another therefore has
another address. With one address for every map, as it was at first, a
browser that had kept pieces of the old file asked for the next piece "if
the file is still the one of that date"; the correct answer to that is the
whole new file, the map library takes a whole file for an error, and the
page had no map until it was loaded a second time. That is what happened the
first time a map was fetched again. It is reproduced by a script that keeps
one Chrome, with its cache, across the replacement of the file: no map
before the change, the map on every visit after it.

The circles and the route are drawn above the streets and under their names:
a route does not cover the name of the street it follows. The name is there
to be read, over a dark line, and not comfortably: a rough edge that is known.

How this was checked: in headless Chrome, with a sample map of Florence from
the PMTiles project in place of the file for Recife, every request of the
page went to the local server, the map was drawn, and labels in the three
fonts, with Portuguese accents, and an icon came out right. That sample is
older than the style and shows only water and land, so the streets were
looked at twice more: on a small map of the streets of Monaco, made for the
purpose in the layout of the current basemap, where the name of a street
showed over the route that follows it; and on the real file for
Recife, on screen, with street names, one-way arrows, buildings and icons of
shops in place. Choosing the build and keeping the previous map when a
download fails have tests; `geotiles` was run with the released `go-pmtiles`
1.31.2 against a local server standing in for the one of Protomaps, and, on
a Mac, fetched the box of Recife from the real one.

The handler has tests of its own. The panel was driven in headless Chrome,
endpoint by endpoint: dragging a marker, clicking the map, clicking a dot and
drawing the area of a search each did what they should, with no script
error. The home page was looked at there too, at
the width of a desk and of a phone: the typeface loaded, the opening carried
the numbers of the server that was running, nothing was asked of another
machine, and nothing ran off the side of a narrow screen. The map library is
version 5, the last one that ships the single script file the page loads.

The server listens on localhost unless `-addr` says otherwise, and has no
limit on how often it is asked: it is not ready to face the internet alone.

## Setting up

Package `internal/geo/setup` is what `geosetup` runs, and what `geobuild` and
`geotiles` are thin commands over. Its rule is that every step is done only
when its result is missing, and that a result gets its name only when it is
complete and checked.

The extract is the large download, and the one somebody else pays for:
Geofabrik asks its users not to fetch the same file over and over. So:

- a copy of the extract that is already on the machine is used, and the
  server is not asked anything, not even whether it has a newer one. A copy
  is a file with the name that was asked for or, for "latest", the name of
  the same extract on any day; it is looked for in the data folder first,
  then where the command is run, then in Downloads, and the one that arrived
  last is taken when a folder has several. A download left half way by this
  program or by a browser has another ending and is not a copy. A copy that
  turns out to be cut short stops the import with an error that names the
  file: removing it is left to the user, and the next run downloads;
- with no copy, the address of "latest" is asked first, without downloading,
  and answers with a redirect to the file of the day. The file is saved under
  that name, which also tells, ever after, what day the data is of;
- a download that stops is kept, ending in `.part`, and goes on from its
  size with a range request, to the file of the day and not to "latest",
  which may have become another file. A lost connection, or one where
  nothing comes for a minute, is taken up again by itself, five times at
  most; after that, or after Ctrl+C, running the command again goes on from
  the same place;
- an answer that is not the piece asked for is not glued to what is here:
  the whole file is asked for instead;
- the complete file is compared with the size the server announced and with
  the MD5 it publishes next to the file. One that does not match is removed,
  so that the next run downloads it again; a server that publishes no
  checksum is accepted, and that is said. Only then does the file lose its
  `.part`.

The stores are built again when they cannot be opened, whatever the reason,
and the index when it is missing, is of another format, or is of other
stores; new stores always get a new index. The map is fetched when there is
none. If only the map fails, the error says that the rest is ready, and it
is: the server then draws the map from the internet.

### The server sets itself up

`geoserver` takes its address first and looks at the data folder after. A
folder that opens is served, as it always was. One that does not is filled
by the server itself, with the code `geosetup` runs (`setup.Run`): the
extract is downloaded, taken up again where it stopped and checked against
its MD5; the stores are built and the extract, which nothing reads again,
is removed from the folder; the index is built; the map of the region is
cut. `-pbf`, `-bbox`, `-map-source`, `-no-map` and `-keep-extract` mean what
they mean to `geosetup`, and a file of tiles given with `-tiles` is the
map, so none is cut.

A server that opens a folder that is complete does not look for an extract
in it and removes nothing: that is the setup's doing. An extract left in a
folder by a setup of before this is removed by the next setup that runs on
it, or by hand.

Meanwhile the address already answers, with something that is not the site
and says so, with the status 503 and `Retry-After: 10`:

- `GET /v1/setup/steps` tells the steps, as described under "Watching it",
  and is the one answer of the list that says 200 besides the files of the
  pages and the page of the setup;
- every other address under `/v1` answers in the form of the API, with the
  code `installing`;
- a page of the site, at its address, is that page under a window that
  cannot be closed and shows the setup. The page comes without its scripts
  (`blocked`, in `cmd/geoserver/install.go`, takes them out of what is
  sent): it looks like itself and does nothing, so no map is started and no
  question is asked of a server that cannot answer yet. The window is
  `cmd/geoserver/popup.html`, put at the end of the page: a `<dialog>`
  opened as a modal one, which is what keeps the rest of the page out of
  reach of the pointer and of the keyboard. The files of the pages are not
  changed for it;
- what the window shows is the page of the setup, the one `geosetup -addr`
  shows, at `/instalacao/`, in an `<iframe>`. Inside a window that page
  shows what a visitor needs: what is happening, each step in a line, and
  the step being done in full. Alone at its address it is the whole page,
  with the request it makes and the JSON that comes back;
- the stylesheet, the typeface and the other files under `/assets/` come as
  they do from the site;
- any other address shows the page of the setup alone.

When the folder is complete the server opens it and puts the site in the
place of all that, from one request to the next (`gate`, in
`cmd/geoserver/install.go`, holds the handler of the moment). The site has
no `/v1/setup/steps`; the page of the setup finds that out, asks for
`/v1/dataset`, gets an answer, and tells the window, which closes and loads
its address again: the same address, with what was written after `#`, is a
page of the site by then, scripts and all. Alone at `/instalacao/`, the
page of the setup goes to the home page instead: the site has no such
address. A page that is not in sight does not ask, and does this when it is
looked at.

The page of the setup tells the window two things, with `postMessage`: how
tall it is, so that the window is as tall as what it shows, and that the
site is there. The window listens to the page it holds and to nothing else.

A setup that fails does not end the server. The step that failed is marked,
the reason goes to the log, and after a wait the server tries again, going
on from what is done: a minute at first, twice as long each time, a quarter
of an hour at most. What stops a setup is most often a network or a server
that is out for a while, and a server is left alone. In the window that is
said as to a visitor, who has no log to read: where it stopped, and that the
server tries again by itself.

One failure is not tried again that often: a download that arrives whole and
damaged, with another MD5 than the one published. Nothing of it is of use,
so it was removed, and the next attempt is the whole download again, 431 MB.
It happened on the first real download of the South, and the second copy, a
minute later, was good: one is chance, and is tried again after a minute.
If it goes on, it is not chance. These failures are counted apart from the
others (`setup.ErrDamaged` tells them, `waits` in `cmd/geoserver/install.go`
counts), and each one doubles the wait, up to an hour: 1, 2, 4, 8, 16 and 32
minutes, then an hour every time. With every download damaged, that is
seven downloads in the first hour and three minutes and one an hour after
that, twenty-nine in a day; at a quarter of an hour it would be some ninety
a day, 40 GB.

The hour is not about the bill of this machine: by AWS's price pages of
November 2026, traffic that comes in is not charged for on EC2, and on
Lightsail it counts towards the monthly allowance but is never billed. It
is about being served at all. Geofabrik's
server is free and counts what each address takes: who runs it described
it, in 2018, as letting some forty files through and then one an hour. That
number is old and may have changed; an hour between downloads stays under
it, and an address that goes over it is served slowly or refused, which is
a site that does not come up. The first tries stay quick, because that is
what solves the case that was seen. A checksum that is published wrong
would be another case, which no waiting solves: the way out is to name
the file of another day with `-pbf`. The log says where it stands:

```
setting up data/geo failed: sul-261118.osm.pbf arrived damaged: its MD5 is de26… and the server publishes 4576…. It was removed: run this again to download it
trying again in 1m0s: downloads that arrived damaged so far, 1, and each one doubles this wait, up to 1h0m0s; what is done stays done
```

Stopping the server and starting it again starts the count again. A
checksum that could not be fetched is not this failure: what came is kept,
and the next attempt asks for the checksum alone.

The import runs inside the server, which is meant to be small. When the
setup is over the memory it used is given back to the system
(`debug.FreeOSMemory`), and the log says how much that was:

```
data/geo is ready, 6s after the server started; the program held at most 239 MB of memory of its own meanwhile, and holds 11 MB now (the files it reads mapped are not in these)
```

That line is from an extract made up for the measurement, shaped like a
built-up region: 20 million nodes on a grid a hundred metres apart and 5.7
million streets of some 700 m. The data folder it makes is 719 MB. Measured
from outside, four times a second, the memory of the program that is not
mapped files peaked at 239 MB; fifteen seconds after the site was up it was
11 MB. No real extract larger than Monaco is on the machine these numbers
are from: for a real one, the line in the log of the server that set it up
is the measurement.

How this was checked. The tests start the server as the program does, on a
folder that does not exist, with a real setup from an extract in a file:
they see the page of the setup and "not yet" while the setup is held, then
the site at the same address, from the same program. They make a setup fail
for lack of its extract, see the step marked and the server go on trying,
put the extract there, and see the site. They see that a folder that is
complete is served with no setup, and that an address that is taken, or a
file of tiles that is named and is not there, stops the program before
anything is fetched. Of 12 deliberate mistakes put into this code, all made
a test fail. The program itself was then run alone on an empty folder, with
headless Chrome open at an address of the panel and a stand-in server
sending the extract of Monaco at 120 kB a second: the page showed the
download, "not yet" came back from `/v1/dataset`, the released `go-pmtiles`
cut the map, and the same address became the panel, its map drawn, with
nobody starting anything; a second page, left behind at the home address,
became the home page when it was looked at.

The window over the pages was checked the same two ways. The tests ask
every address of a server that is setting itself up: each page of the site
comes without a script but the one of the window, the page of the setup is
at its address, the files of the pages come, and after the setup none of it
is left. Of 16 deliberate mistakes in that code, all made a test fail. In
headless Chrome, with the server alone on an empty folder: the page of the
panel was under the window, with its stylesheet and no map; a click on a
link of it, Esc and Tab changed nothing; the window showed the download as
it came, was as tall as what it showed and fitted a phone; no page asked
anything about the map; and at the end the window went away and the address,
with the request written after its `#`, was the panel asking that request.
A page left behind at the home address became the home page, and the page
of the setup left alone at its address went there too. With the extract
arriving with a wrong MD5, the window said where the setup stopped and that
the server tries again. Of 15 deliberate mistakes in the two pages, 14 made
a check fail at once. The other, a window that listens to anyone, showed
that the check for it could not tell a page that loaded itself again from
one that stayed; it can now. Only Chrome was used: Safari, Firefox and a
real phone were not. A browser older than March 2022 has no `<dialog>` and
shows the page with no window over it, and nothing to do in it.

The removal of the extract was checked in the tests of the setup: after a
setup from nothing the folder has no extract; a store that is lost brings a
new download, and that extract goes too; an extract left by a setup that
was interrupted is built from, with nothing asked of the server, and goes
after; the file of another day, the one named "latest" and a piece of a
download go, and the extract of another region, a checksum, a browser's
half download, a folder with the name of a file and what a link points to
stay; a copy found in another folder stays where it is; a file named by its
path stays, even in the data folder; with `-keep-extract` all stay; and in
a folder that is complete and read-only the file that cannot be removed is
told and left. Of 12 deliberate mistakes in that code, 11 made a test fail
for any user, and the twelfth, a failure to remove that is not told, only
for a user who is not root, for whom alone a folder can be read-only. The
two programs were then run alone against the stand-in for Geofabrik, the
server and `geosetup`: each downloaded the extract of Monaco, built the
stores, said that it removed the extract, and left none in the folder.

The waits were checked as numbers and as time. As numbers: the wait after
each failure of a row of them, of one kind, of the other and mixed, for the
waits of the server left alone, down to the seven downloads of the first
hour and the twenty-nine of a day. As time: a server whose setup answers "damaged" six times was
seen to begin each new attempt no sooner than the wait it had announced,
which doubled up to the most. The failure itself is told from the others
where it is born: a file with another MD5 is that failure, through
`setup.Run`, and neither a checksum out of reach nor a setup that was
stopped is. Of 12 deliberate mistakes in this code, 11 made a test fail at
once; the other, a server that computes the wait and then waits the first
pause every time, showed that the test measured the whole and not each
wait. It measures each one now.

### Watching it

With `-addr`, `geosetup` answers at that address while it works, with two
things and nothing else: a page, and the endpoint the page reads.

`GET /v1/setup/steps` takes nothing and answers in the form of the API of
the site (see "The API"), with one item for each step of this setup, in the
order they are done:

```json
{"step": "extract", "state": "running", "started": "2026-11-18T18:45:50Z", "finished": "", "bytesDone": 417216, "bytesTotal": 1759101}
```

- `step` is one of `extract` (the download), `stores` (the import), `index`
  and `map`. With `-no-map` the map is not a step, and the list has three.
- `state` is one of `waiting`, `running`, `done`, `skipped` and `failed`.
  A step is skipped when there was nothing to do: what it makes was already
  in the folder, or, for the extract, a copy was on the machine or the
  stores did not have to be built. When the setup stops with an error, the
  step that failed is the one that was being done or, if none was, the next
  one, whose turn it would have been.
- `started` and `finished` are instants, empty until the step starts and
  ends, and in a step that was skipped.
- `bytesDone` and `bytesTotal` say how far the two steps that work through a
  file are: how much of the extract has come, counting what an earlier run
  left, and how much of it the import has read. The import reads the file
  once, from start to end, so what was read says how far it is; it does not
  say how long is left, because a megabyte of ways takes longer than one of
  nodes. The index and the map have no size to tell, and both are zero.

The steps are told by the setup itself as it goes: package
`internal/geo/setup` takes a `Progress` in its options and tells it when a
step starts and ends and how many bytes went by; `Run` without one does
exactly what it did before. Reading it costs a lock and a copy of four
small records.

The page is one file, compiled into `geosetup`, and asks for the steps every
second while it is in sight. It shows them as a list, with a bar and the
figures for a step that has a size, and for the download also the speed,
worked out from the readings of the last ten seconds, and a rough time
left. It is in the colours of the site and in the typeface of the system:
the typeface of the site is a file of `geoserver`, another program.

The address is meant to be the one the site will have, so that whoever
opened it sees the installation and then the site without doing anything:

- when the setup ends, `geosetup` shuts its server down and the address is
  free. If the steps were asked for in the last five seconds, somebody is
  looking: the program first waits, three seconds at most, for that page to
  ask once more, so that it sees how the setup ended and not just a
  connection refused. With nobody looking it waits for nothing;
- the page, finding nobody at the address, asks for `/v1/dataset`, which
  only the site has. When that answers, it goes to `/`, which is the home
  page by then. The page of the setup is sent with `Cache-Control:
  no-store`, so that a browser never shows it in place of the home page;
- when the setup fails, the page says at which step, and that the reason is
  in the terminal. The message of the error is not put in the answer: it
  names files and folders of the machine, and this address may be open to
  the network.

An address that is taken is refused at once, before anything is downloaded.

How this was checked. The tests run the setup with a `Progress` in every
case they already had (from nothing, each thing missing in turn, half a
download, a download not checked yet, no map, a damaged extract, a file
that is not an extract, a map that cannot be fetched) and compare the
states; one watches a download while a stand-in server holds it half way.
The endpoint is compared with its text, character for character. The
closing of the address is tested with a page that comes back, one that does
not, one that looked long ago and none. Of 32 deliberate mistakes put into
this code, all made a test fail at once.

The program was then run as it is, with headless Chrome looking at its
page, against a stand-in server that sends the extract of Monaco at 120 kB
a second: the bar only grew, over some seventy readings, the released `go-pmtiles` cut
the map, the page read the end, `geosetup` ended, `geoserver` was started
at the same address and the page went to the site. With a synthetic extract
of 379 MB given as a file and no map, the import was followed to past 40%
and interrupted with Ctrl+C: the page said at which step it stopped and how
far; run again, it was shown again; killed outright, the page said that the
installer did not answer and kept the last reading. With a wrong checksum
on the stand-in, the page said that all came and the check did not pass.
What was not run is the real thing, Brazil from Geofabrik with a browser
watching, and the containers: `compose.yaml` still runs `geosetup` without
`-addr`.

How the rest was checked. The tests run the whole setup on an empty folder
against local servers that stand for Geofabrik and Protomaps, then remove one
result at a time and run it again, counting what is asked of the servers:
nothing for what is already here. The download has a server that misbehaves
on request: it drops the connection, goes silent with the connection open,
ignores ranges, answers with another piece, ends an answer early, publishes
a wrong checksum or none. Of 44 deliberate mistakes put into the code, 40
made a test fail at once; the four that did not each got a test that does.
Outside the tests, the command was run from nothing with a
slow stand-in server and the extract of Monaco: stopped with Ctrl+C a third
of the way, run again (it asked for bytes 589,824 onward), and the stores
came out byte for byte the ones `geobuild` makes from the same file. The
released `go-pmtiles` cut the map, after being "installed" by a stand-in for
the `go` command. With an old copy of the extract in a Downloads folder and
a newer file on the stand-in server, the server got no request at all.

Then for real, on a Mac, into an empty folder: "latest" was
`brazil-261110.osm.pbf`, 2,104.5 MB that came in 5 min 2 s; its MD5 was the
one Geofabrik publishes next to the file; the import took 34 s and the index
16 s; the map of Recife, 17.2 MB, 11 s. The second run found all three
things there and did nothing. What that run did not exercise is a connection
lost half way through the real download: resuming was only seen against the
stand-in.

## In containers

```sh
docker compose up --build      # then open http://localhost:8080
docker compose down
```

The image (`Dockerfile`) holds the programs of this repository and
`go-pmtiles`, on a base with no shell and no package manager, run by a user
that is not root: about 100 MB, most of it `go-pmtiles`. It holds no data. The data
folder is a volume, and `compose.yaml` runs two containers over it, one after
the other: `setup`, which is `geosetup`, and then `server`, which starts only
if the first one ended well.

On this machine the volume is the data folder of the project, `./data/geo`,
so what is there is used; and the project folder is shown to `setup`,
read-only, so that an extract lying in it is found instead of downloaded. On
Linux the folder has to belong to the user of the container before the first
run (`sudo chown 65532 data/geo`); otherwise `geosetup` stops at once, saying
that the folder cannot be written to. Docker Desktop needs no such thing.

How this was checked: only in part. The two base images could not be
fetched where this was written, so the image itself was never built there.
What was built is the last stage of the `Dockerfile`, word for word, over a
stand-in base made by hand (no shell, certificates, user 65532), with the
programs compiled by the same command and the released `go-pmtiles`. On that
image the real `compose.yaml` did what it says: `setup` found the extract in
the project folder, built the stores as user 65532, cut the map and ended;
`server` then answered on the published port; a second `up` took a second.
The first stage, which compiles `go-pmtiles` from source, was first run by
whoever built the image for the first time.

## On AWS

```sh
bash deploy/aws/up.sh          # about ten minutes; prints the address and waits until it answers
bash deploy/aws/status.sh      # what the machine is doing, in its own words
bash deploy/aws/down.sh        # deletes everything, and checks that nothing is left
bash deploy/aws/account.sh     # what there is in the whole account, the site's and not: it only reads
PAID=yes bash deploy/aws/bill.sh   # what the account spent this month, by service: AWS charges US$ 0.01 to tell

DOMAIN=example.com bash deploy/aws/up.sh     # the same, at https://example.com (see "With a name, over HTTPS")

bash deploy/aws/menu.sh        # all of it from one menu, and everything removed when the site is not needed any more
```

`up.sh` creates one CloudFormation stack (`deploy/aws/stack.yaml`): a firewall
rule that lets port 80 in, and one machine with a 30 GB disk. There is no SSH
key, no permission given to the machine, and no fixed address unless the site
is given a name. When it starts, the
machine installs Docker, clones the public repository, builds the image and
starts the server, which sets itself up (the extract comes straight from
Geofabrik to it) and then serves the site. From the moment the server
starts, some minutes in, the address answers: with the page of the setup and
its steps while the data is fetched and built, with the site after. The
machine follows what the server writes, and `status.sh` shows it. If the map
of the city cannot be fetched, the machine starts the server again without
it, and the site draws its map from the internet; anything else that fails,
the server tries again by itself; and if after 40 minutes there is no site,
or the server ends as soon as it starts, the machine says so and ends itself
in 30 minutes. `up.sh` needs the AWS CLI with credentials, and the code
pushed: the machine builds what is in the repository, not what is in this
folder, and the script says so when the two differ. A repository that cannot
be read without a login is refused before anything is created.

What it costs, at the prices of November 2026 (they change: check
[the instance](https://aws-pricing.com/t4g.large.html) and
[the address](https://aws.amazon.com/blogs/aws/new-aws-public-ipv4-address-charge-public-ip-insights/)):

| | São Paulo (`sa-east-1`, the default) | N. Virginia (`us-east-1`) |
|---|---|---|
| The machine, `t4g.large`: 2 processors, 8 GB, arm64 | US$ 0.1072 an hour | US$ 0.0672 an hour |
| Its public address | US$ 0.005 an hour | US$ 0.005 an hour |
| Its disk, 30 GB | not looked up; a few US$ a month | |

A demonstration of three hours is about 35 cents of a dollar. The cost worth
guarding against is the machine nobody remembered: about US$ 80 a month. So:

- the first thing the machine does is schedule its own end, `HOURS_TO_LIVE`
  hours ahead (6 unless said otherwise, 72 at most). A shutdown from inside
  terminates it, disk included;
- if preparing the site fails, it ends itself in 30 minutes instead;
- `down.sh` deletes the stack and then asks AWS for any machine, disk or
  firewall rule that still carries the name of the stack. It ends with
  "nothing is left", or with the list of what is. The one thing it keeps,
  and says it keeps, is the fixed address of a site with a name.

A site that has to be found day and night is the other case, and is asked
for in so many words: `HOURS_TO_LIVE=0`. The machine then sets no end for
itself and stays until `down.sh`; one that fails to prepare the site still
ends itself in 30 minutes. `up.sh` says it before and after, `status.sh`
says it beside the machine, and the menu says it at its top, each time it
is opened. The cost is then the month's. A `t4g.small`, which the South of
Brazil was served from, was US$ 0.0268 an hour in São Paulo in November
2026: about US$ 20 a month, and US$ 3.65 more for the address, and the
disk.

A machine that is up is left as it is. `up.sh` run again for the same site
creates nothing and only waits for the site again: it does not ask
CloudFormation a second time, because the system image is looked up at each
asking, and a newer one, which Amazon publishes every few weeks, would
replace the machine, and the site and its certificate with it. Run for
another kind of machine or another end, as for another name, it says what
is up and stops: `down.sh` first.

São Paulo is the default because the people looking at the page are in
Brazil; `AWS_REGION=us-east-1` is cheaper and farther. The 8 GB are for the
import, which looks coordinates up all over a 2.6 GB file: it should stay in
memory. Other settings are at the top of `up.sh`.

The machine and its disk were sized for the whole of Brazil, which is what
the site held when this was written. With the South, the default since 19
November 2026, less should do; how much less is not measured yet, and the
defaults of `up.sh` were left as they were.

An account opened since July 2025 and still in the Free plan launches only
[a handful of instance types](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/ec2-free-tier-usage.html),
and `t4g.large` is not one of them. `INSTANCE_TYPE=m7i-flex.large` is: 8 GB
too, on an Intel processor, and `up.sh` picks the system image to match. The
credits of that plan pay for it; the plan itself closes the account after
six months.

Limits: without `DOMAIN`, plain HTTP, on the address of the machine; open
to anyone unless `ALLOWED_CIDR` says otherwise. A machine that stays is not
kept up to date: its system is the one of the day it started, and so is its
certificate.

### The keys: the visits, and the rest of the map

Two things the server can be given are not for a public repository: the key
the visits to the pages are told to, and the address of tiles on the
internet for the parts of the map its file does not cover, which usually
carries a key of its own. They are kept in one file in the home folder,
outside the project, that only its owner can read:

```
~/.portfolio-geo-keys

VISITS_KEY=sixteen-or-more-letters-and-digits
TILES_ONLINE=https://tiles.example.com/v4/{z}/{x}/{y}.mvt?key=...
```

The menu writes it, at its ninth choice: it draws the key of the visits
from the system, 32 letters and digits, or takes one that is pasted, and
never shows a key whole. `up.sh` reads the file, or `VISITS_KEY` and
`TILES_ONLINE` from the environment when they are there, and gives both to
the stack, which hands them to the server as it starts. An update of the
project does not touch the file, and nothing of it can be committed by
mistake: it is not in the folder.

- **How they travel.** As two parameters of the stack that AWS does not
  tell back, and from there into the script of the machine, which whoever
  has the account can read, and nobody else. The scripts do not write
  them, the machine does not write them on its console, and the server
  names in its log only the host the tiles come from.
- **The key of the tiles is no secret from visitors.** The browser fetches
  those tiles itself, so their address, key and all, is in the page for
  anyone who looks. Out of the repository, it is not found there by the
  programs that look for keys; which sites may use it is for its provider
  to hold it to.
- **A machine has the keys it started with.** The stack keeps a mark of
  them, which keys there are and a number that changes when either does,
  since the keys themselves are not told back. Asked for other keys than a
  machine that is up has, or for keys when it has none, `up.sh` says so and
  stops, and the menu offers to replace the machine.
- **Reading the visits.** `bash deploy/aws/visits.sh`, the tenth choice of
  the menu, sends the key to the site and writes what comes to
  `visits-<site>-<date>-<time>.csv` in the Downloads folder: four things a
  line, `day,from,pages,visitors`, for a text editor or a spreadsheet. Only
  over HTTPS: to a site without a name the key would travel in the clear,
  and it is not sent. The key goes to `curl` by its input, not among its
  arguments, which any program of the same computer can list.
- **The visits go with the machine.** The file is on its disk. So the menu
  fetches them before it takes a machine down, replaces it or removes
  everything, and asks whether to go on when it cannot. A machine that was
  started without the key counts its visits and can tell them to nobody:
  what it counted is lost with it.

### The weekly reminder

A machine that stays is a machine that can be forgotten. So, for as long as
the site is not taken down, AWS can write once a week to say that it is
still there and still being paid for, and how to turn it off:

```sh
REMINDER_EMAIL=somebody@example.com bash deploy/aws/reminder-on.sh
bash deploy/aws/reminder-off.sh
```

Every Monday at nine in the morning, by the clock of Recife. The address is
of the same kind as the keys, not for the repository: the menu, at its
eleventh choice, asks for it and keeps it in the file of keys, as a line
`REMINDER_EMAIL=...`, and the scripts write it only by its first letter and
its domain.

- **A stack of its own.** `deploy/aws/reminder.yaml`, as
  `portfolio-geo-reminder`: a topic the address subscribes to, a schedule,
  and the role the schedule publishes as, which can publish to that topic
  and nothing else. It comes and goes without the machine of the site
  being touched, and costs nothing that can be measured: a message a week.
- **The address has to confirm.** AWS writes to it once, a message called
  "AWS Notification - Subscription Confirmation", and sends no reminder
  until the link in it is opened. `status.sh` and `reminder-on.sh` say
  whether it has been. Run again, `reminder-on.sh` tells the reminder what
  the site is now, and asks for a new confirmation only when the address
  is another.
- **It goes with the site.** `down.sh` turns it off, since a reminder of a
  site that was taken down would say what is not so; `KEEP_REMINDER=1`
  leaves it, which is what the menu does while it replaces one machine by
  another. The menu turns it on after bringing the site up, when it has an
  address, and says so at its top.
- **What it knows.** That the site was brought up and was not taken down
  by these scripts. Not that the site answers: nothing looks at the site
  from outside, and the message says so. A machine with an end, which ends
  itself, leaves its stack and its reminder behind until `down.sh`.

### The whole account

The scripts above look at the site: its stack, in its region. An account
can have more in it than that, from other days and other projects, and a
message from AWS about something the site does not use, or a line on the
bill, is how it is usually found out. So:

```sh
bash deploy/aws/account.sh
```

In every region the account has on, it lists the kinds of thing AWS charges
for by the hour or by the month: machines, disks, copies of disks, reserved
addresses, NAT gateways, load balancers, databases of RDS. And two that cost
nothing by being there but explain such a message: the stacks of
CloudFormation and the identities of e-mail of SES. And, for the account as
a whole, the buckets of S3 and the zones of names of Route 53. One line a
thing, of five parts with a tab between them: whose it is, `site` or
`other`, where, what, its name, and what there is to say of it.

- **It only reads.** It asks AWS to describe and to list, and nothing
  else: nothing is made, changed or removed, and AWS does not charge for
  those questions.
- **What is the site's.** What the stack made, in its region: the machine,
  the disk that machine uses, the fixed address kept under the name of the
  stack, and the stack itself with the one of the reminder. A stack of the
  same name in another region is not the site's.
- **Not seen is not nothing.** When AWS does not answer for a kind of thing
  in a region, for the lack of a permission say, a line beginning `unseen`
  says so, with the name AWS gives the error. A service a region does not
  have is nothing there, and no line.
- **An address of e-mail is not written whole,** as everywhere in these
  scripts: its first letter and its domain.
- **What it does not see** is every other service of AWS, and what any of
  it costs. The bill is where all of it shows: in the console, Billing and
  Cost Management, Bills.

The thirteenth choice of the menu runs it and says what it found in
Portuguese: first what is the site's, then the rest, with how AWS charges
for each kind that was found, and apart what could not be looked at.

### What the account has spent

What `account.sh` lists is what there is, not what it costs, and only of
the kinds it knows. What the account has spent is AWS's to tell, and it
tells it for the whole account, every region and every service:

```sh
PAID=yes bash deploy/aws/bill.sh
```

From the first day of the month to today, a line for each service with
what AWS says it cost, the dearest first, and those that were used and
cost nothing with 0.

- **The question is not free.** Cost Explorer, which answers it, charges
  US$ 0.01 a question, on the bill of the account. So the script asks
  nothing, not even who is asking, unless `PAID=yes` says the cent is
  agreed to; and then it asks once. When AWS has more services to tell
  than came in one answer, it says so in a last line and does not ask for
  the rest.
- **The same is free to read** in the console: Billing and Cost
  Management, Bills.
- **Cost Explorer has to be on** in the account. That is done once, in the
  console, and cannot be undone; for a day after it AWS has nothing to
  tell.
- **The amounts are AWS's own,** with all their decimals, by the days of
  its clock, which is UTC, and up to a day late. While the month is not
  closed they are an estimate, and the line of the period says so.

The fourteenth choice of the menu says the price, asks, and only after a
yes runs it: the amounts as money, the total, and apart the services that
were used and cost nothing.

### From a menu

```sh
bash deploy/aws/menu.sh
```

One screen for all of the above, for whoever would rather choose than
remember. It speaks Portuguese, the language of who it was made for. At the
top it says what there is on AWS at that moment and what of it is being paid
for: the machine, the fixed address, both, or nothing. Below, by number: see
what the machine is doing, bring the site up, take it down, give the fixed
address back, remove everything, log in, install or update the AWS CLI, the
choices, the keys, fetching the visits, the weekly reminder, the site run
on this computer, a look over the whole account, and what the account
spent this month. It does nothing to AWS that the scripts beside it do not
do: it asks, calls them and shows what they say.

- **The choices are kept.** The name of the site, the machine and the hours
  are asked once and kept in `~/.portfolio-geo-aws`, a file of `NAME=value`
  lines with nothing secret in it. The machine, before any is chosen, is
  the `t4g.small`: the smallest one the site was brought up on. The hours
  are those after which the machine ends itself; 0 is a machine that stays,
  and the top of the menu then says so, with the words "e custando".
- **A site with a name is not brought up without it by oversight.** When
  a fixed address is reserved and the choices have no name, bringing the
  site up asks for the name first: without it the machine comes up at
  another address, with no HTTPS, and the names of the domain lead to
  nothing. Enter at the question still brings it up without one. And the
  top says so whenever a machine is up without a name while a fixed address
  is reserved.
- **A machine that is up and is not the one the choices ask for is
  replaced, asked.** Another name, another machine, another end or other
  keys: the menu shows the two side by side and, on a yes, takes the one
  down and brings the other up, keeping the fixed address. It says that the new one asks
  for another certificate, of the five a week.
- **A machine that is up as the choices ask can still be behind the code.**
  A machine builds the code once, as it starts: what is pushed afterwards
  is not on the site until another machine is made. So the stack keeps the
  commit its branch was at when it was asked for, and the second choice,
  finding the site up as asked, reads what the branch has now and says the
  two; then what publishing takes, which is the machine taken down and
  another brought up, ten to fifteen minutes with the site away and another
  certificate; and asks. On a yes it does the two in one go, keeping the
  fixed address and the weekly reminder. It warns when this computer is at
  another commit than GitHub, or has changes that were not committed: what
  was not pushed is not what a machine builds. When the branch cannot be
  read, the machine that is up is not taken down, since a new one would
  have nothing to build. And a machine made before the commit was kept is
  said to be so, and asked about all the same.
- **The site here, before it goes there.** The twelfth choice runs the
  server on this computer, from the code as it is in the folder of the
  project (`go run ./cmd/geoserver -data data/geo -addr localhost:8080
  -no-visits`), and opens the browser at it once it answers: a change is
  seen before a machine is given it. Nothing of AWS is touched, no visit
  is counted, and Ctrl+C comes back to the menu.
- **Removing everything is one choice,** the fifth, for when the site is
  not needed any more. It asks for a word to be typed, deletes the stack,
  gives the fixed address back, and then looks over the region for anything
  of the kinds a site like this could leave: machines, disks, reserved
  addresses, copies of disks. Whatever it finds it shows, the site's or
  not, and touches none of it. It says what it cannot see, other regions
  and other services, which choice looks over the other regions, the
  thirteenth, and where all of it is seen: the bill.
- **A fixed address given back leaves the domain pointing at it.** AWS hands
  the address to the next one who asks, and whoever gets it answers at the
  names of the domain, and could have a certificate for them. So the menu,
  and `down.sh`, say it each time: remove the two entries of the domain.
- **Installing the AWS CLI** fetches the installer Amazon publishes for the
  system, a package on a Mac and an archive on Linux, and runs it, which
  asks for the password of the computer. On a Mac the package is installed
  only if it shows as signed by Amazon Web Services.
- **Ctrl+C in the middle of a step** stops the step, not the machine on AWS,
  and comes back to the menu; at the menu it leaves.

How it was checked: by typing into it, with the same stand-ins as the
scripts and a few more, for the system it runs on and for what installs a
program: 380 checks. Of 114 deliberate mistakes, 105 made a check fail at
once. Five showed a situation with no check, which now has one. Four showed
words the checks cannot tell from none: two were taken out, and two were
left, a value emptied before it is read anew and a file made private as it
is written, a moment before it is made private again.

The first time it was used on a Mac against AWS, on 28 Nov 2026, it brought
a machine up without the name of the site, because the choices had none and
nothing asked: the fixed address stayed with no machine and the domain led
to nothing. The second point above is what came of it. Not run: every path
of it on macOS, whose bash is an older one (the menu uses nothing that needs
a newer one, but that was read, not run); the new question and the taking
down before bringing up, against AWS; and the installer of Amazon itself.

### With a name, over HTTPS

```sh
DOMAIN=example.com bash deploy/aws/up.sh
```

The site is then at `https://example.com`, with a certificate of Let's
Encrypt for that name and for `www.example.com`; whoever comes without
HTTPS, or by the name with `www`, is sent to it. It takes two runs the first
time, because one step is done by hand, where the names of the domain are
kept:

1. **The first run reserves a fixed address and stops.** It prints the
   address and the two entries the domain needs, both of type A: the name
   and the name with `www`, leading to that address. No machine is created.
   For a domain ending in `.br` the entries are made at registro.br, in the
   advanced mode of the addressing of the domain.
2. **Every run looks where the names lead**, with `dig`, before it creates
   anything. While either name leads elsewhere, to two addresses, or also
   has an address of the long kind (AAAA), it says which, and stops. Let's
   Encrypt gives the certificate to whoever answers at the names: a machine
   that is not there yet would be paid for and get none. It asks the
   servers of the domain themselves, from the root down (`dig +trace`), as
   Let's Encrypt does: the resolvers of one's own network can go on giving
   the old answer for an hour or two after the entries are made, and are
   asked only when the first way gives nothing. When they are behind, the
   run says so and goes on, and waits for the site at the fixed address
   itself; a browser on that network finds the site when they catch up.
3. **Once they lead to the address, the run goes on as always**, and the
   machine does three things more as it starts. It waits until the fixed
   address is its own; it asks Let's Encrypt for the certificate, with
   certbot, from its official image; and it starts the server with that
   certificate and `-site https://example.com` (see "Over HTTPS"). The
   certificate is asked for first, before the ten minutes of building: when
   it cannot be had, the machine says why and ends itself in 30 minutes.

What it adds to the bill is the address. A public address costs US$ 0.005 an
hour whoever has it, so with the machine up the fixed one costs what the
other would; but it is kept when the machine is gone, so that the names go on
leading to the site the next time, and kept it costs about US$ 3.60 a month.
`down.sh` says so each time, `status.sh` too, and `RELEASE_ADDRESS=1 bash
deploy/aws/down.sh` gives it back: the next address will be another, and the
two entries have to be made again.

- **The terms of Let's Encrypt are accepted by running it.** The machine
  answers yes to [them](https://letsencrypt.org/repository/) in the name of
  whoever runs `up.sh` with `DOMAIN`. No e-mail address is sent: an account
  with none is made, at each start.
- **A name gets few certificates a week.** Let's Encrypt gives
  [five for the same names in seven days](https://letsencrypt.org/docs/rate-limits/),
  and every machine asks for one. `TEST_CERTIFICATE=1` asks their staging
  servers instead: the certificate is one no browser trusts, it does not
  count, and everything else is the same. It is for trying the way there;
  `up.sh` and `status.sh` take such a site as answering, and say what it is.
- **The certificate outlives a machine with an end,** which is 72 hours at
  most. A machine that stays outlives its certificate: the one of 27
  November 2026 was good until 25 February 2027, three months, and nothing
  renews it. Before it ends, the site is taken down and brought up again,
  which asks for a new one.
- **A machine keeps the name it started with,** and its kind and its end.
  It asks for the certificate, starts the server and sets its end once.
  `up.sh` with another `DOMAIN`, or with none, while the stack is up, says
  so and changes nothing: `down.sh` first.
- **With a name the site is open to anyone.** `ALLOWED_CIDR` cannot narrow
  it: Let's Encrypt checks the names from addresses it does not publish.
- **The address is found by a tag.** It is reserved outside the stack, with
  the name of the stack and `-address` in its `Name`. Another `STACK` is
  another address.

How this was checked. Once on AWS itself, and the rest without it.

On 27 November 2026 the scripts were run for real, by the author, with the
name of this site: the template, the fixed address, the two entries at
registro.br, the certificate of Let's Encrypt asked for by certbot from its
image, and the site at its name over HTTPS, the map drawn from the file on
the machine. On the `t4g.large` the site answered some seven minutes after
the machine started. That run was of the script as it was then, which
filled the data folder with `geosetup` before starting the server: the
server setting itself up, with the page of the setup at the address
meanwhile, has run in a container but not on AWS yet. Two mistakes came out
of that day and are mended: `up.sh` asked the resolvers of the machine it
runs on where the names lead, which were an hour behind the servers of the
domain; and its first mending wrote over the variable that held the folder
of the script, so that the template was not found. The stand-in for `aws`
took any path for a template; it refuses one that is no file now.

Without AWS: the template passes `cfn-lint`, and the scripts `shellcheck`.
The three scripts were run against stand-ins for `aws`, `curl`, `dig` and
the clock that answer like the real ones in each situation they handle: 443
checks, among them no credentials, a private repository, a stack left by a
failed attempt, a machine that ended itself, a site that never answers or
that is still setting itself up, something left behind after deletion,
every way the names can fail to lead to the address, the servers of the
domain and the resolvers of the machine saying different things, a stack
that is up under another name, on another kind of machine or with another
end, one that is up as asked, of which CloudFormation is not asked again,
hours that are no hours, a machine asked to stay, keys from the file and
from the environment, keys that will not do, a stack that is up with other
keys or with none, the visits fetched with the key, refused with another,
and not asked of a site without a name, the weekly reminder turned on,
changed, turned off, left half made by a failed attempt, kept through a
change of machine and taken away with the site, an address that cannot be
reserved or given back, and, without `DOMAIN` and without keys, the same
questions to AWS and the same words as the scripts had before the site
could have a name. What the reminder sends is put together here as
CloudFormation would and read as the request it is: a topic, a subject of
plain letters, a message.

The script the machine runs at its first start was taken out of the template
and run as root with real Docker: 147 checks, in twelve situations. The image
there is a stand-in made without the network, with the programs of this
repository, the same user and the same command; Let's Encrypt is a stand-in
that leaves the files as certbot does, links included, signed in three
steps; the address service of the machine, `dnf`, `git` and `shutdown` are
others; and the extract is a small one left where the server looks for one
before it asks the internet. With them: the server set itself up in its
container and served, on port 80 and, with a name, over HTTPS in HTTP/2
with the certificate verified, port 80 and the name with `www` sent to the
site; with nothing to build from, the address showed the page of the setup
and its steps, the server said what failed and that it would try again, and
when the extract was put there it went on by itself to the site; with the
map out of reach, the machine started the server again without it; with
nothing to build from, ever, it gave up after its 40 minutes; with a key
that was not the certificate's, or a Docker that would not start the
server, it gave up at once; and an address that never became the machine's,
or a certificate refused, ended the script before anything was built. In
all of these that fail, the end of the machine was moved to 30 minutes.
Asked to stay, the machine set no end for itself; its server, started again
as Docker does when a machine restarts, served from what it had, fetching
nothing; and failing, it still set its end at 30 minutes. Given the keys,
the server told the visits to who sent their key and to nobody else, with a
name and without one; the page of the map had the address of the tiles;
and neither key was on the console. Of 148 deliberate mistakes put into the
scripts and the templates, 144 made a check fail at once, and the four that
did not got a check that does.

Publishing new code from the second choice was checked with the same
stand-ins: 41 more checks, of the site up at the commit GitHub has, at
another, and at one that was never kept; of GitHub not answering; of this
computer at another commit and with a change not committed; of a yes, a no
and no answer, counted by what is taken down and what is asked for, and in
which order; with the reminder on, with a test certificate and without a
name; and of a machine still starting, and of one that stopped. Of 16
deliberate mistakes put into it, all 16 made a check fail. The commit is
kept in the template as a parameter nothing is built from; that AWS takes
the template with it was not seen, since no stack was made with it here.

`account.sh` and the thirteenth choice of the menu were run against the
AWS command line itself with AWS taken out: the program pip installs, in
its version 1, reading the command line, applying `--query`, writing
`--output text` and saying an error as it does, and only its call to AWS
replaced by answers read from files, each checked against the description
AWS publishes of that answer, so that none has a part the real one lacks.
76 checks: an account with the site up and with things that are not the
site's beside it, in another region and in no region; a machine that
ended, a gateway that was deleted and the copies other accounts made
public, which are not listed; a stack of the same name in another region;
another stack and another region for the site; a question AWS refuses, a
service a region does not have, regions that cannot be listed, no
credentials, no command line; an account with nothing; that nothing is
asked of AWS but to describe, to list and who is asking; and that no folder
or file is left behind. Of 28 deliberate mistakes put into the two, 25 made
a check fail at once, and the three that did not got a check that does.

`bill.sh` and the fourteenth choice were run the same way. 67 checks, of
which the first is a count: how many times AWS is asked what the account
spent. None without `PAID=yes`, whatever else is said in its place; none
when the menu is answered anything but yes; once after a yes, and once
still when AWS has more to tell. Then the days asked about, on the first
and on the last day of a month and in a February of 29 days, with the date
of macOS and with that of Linux; the order and the form of the amounts,
with one of less than a cent, one that cost nothing, one that came back to
the account and one in another currency; and what is said when Cost
Explorer is not on, when the login may not see the costs and when AWS has
no figures yet. Of 28 deliberate mistakes put into the two, all 28 made a
check fail.

Not run: the map cut out of the Protomaps basemap inside the stand-in image
(on AWS it was), and the bash of macOS in every branch of the scripts,
though the ones taken on 27 November ran on it. The server setting itself up
on AWS was seen on 28 November 2026: at the name, over the certificate, the
page of the setup showed the first of its four steps, the extract being
fetched, less than a minute after the machine could answer.

Not run either: a machine that stays, on AWS, and what weeks do to one. A
restart of the machine was imitated here by starting its container again,
no more. That CloudFormation would replace a machine for a newer system
image was not tried: it is what its documentation says of a changed image,
and `up.sh` does not ask.

Nor the keys, on AWS. That the AWS CLI takes an address with `?`, `&` and
braces as the value of a parameter, and that CloudFormation hands both
keys to the script of the machine, is how the two are documented and how
the stand-ins behave; neither was run there, nor was `visits.sh` against
the real site.

Nor the weekly reminder. Its template passes `cfn-lint`, and its parts are
the documented ones: a schedule of EventBridge Scheduler whose target is
the publishing of Amazon SNS itself, as a role that may do only that. That
AWS makes the role in time for the schedule, sends the confirmation, and
delivers the message with its subject and its lines as written, was not
seen.

The look over the whole account was not run against an account here
either: what AWS answers was made up from its descriptions. It was then run
once against a real account, on the Mac of who the site was made for:
seventeen regions looked in, what is the site's told from what is not, and
nothing it could not look at. Which version of the command line and of bash
ran it there was not noted, nor how long it took; and what a login without
a permission is told was still not seen.

Nor `bill.sh`, against an account: nothing was asked of Cost Explorer, and
no cent was spent to check it. What it answers was made up from the
description AWS publishes. The words AWS uses when Cost Explorer is not on
were written from memory of them, not read from AWS: if they are others,
the menu still shows what AWS said, and only does not explain it.

## Where the questions have answers

A demonstration needs points the map knows well: a bus stop with no bus line
mapped near it shows an empty list, however right the answer is.
`geoscan -suggest` finds such points in a city, from the data itself: the
stops with the most lines, and pairs of stops with lines in common.

### Porto Alegre, on the South

The pages open at the Mercado Público, in the centre (`-30.0275,
-51.2281`), a point taken from the published coordinates of the building.
The data of 11 June 2026 has 26 bus stops and 27 bus lines within 200 m of
it, and 32 cash machines and banks within 500 m.

The second point is not the same for the car and for the bus. By car the
pages go to the side of the Beira-Rio stadium on Avenida Padre Cacique,
4.2 km to the south (`-30.0647, -51.2335`). No bus line passes within 200 m
of both: the lines that pass by the stadium are found, in the list below, at
stops some 450 m south of the Mercado and beyond. So the page of the buses
opens with a pair of its own, taken from the list below: from one of those
stops (`-30.031517, -51.2280538`) to another 3.1 km further south
(`-30.0596265, -51.2286771`), with eleven lines passing by both. Between the
Mercado itself and the south end of Cidade Baixa (`-30.044835, -51.219729`),
a pair its author found by hand on the page, there are three, the circular
C2 among them.

What `geoscan -suggest 15000` around the Mercado said on 19 November 2026:

| Point | Bus lines within 200 m | Cash machines within 500 m |
|---|---|---|
| `-lat -30.0239936 -lon -51.2207305`, stop "Igreja universal" | 80 | 7 |
| `-lat -30.0297265 -lon -51.2241292` | 41 | 1 |
| `-lat -30.0315170 -lon -51.2280538`, some 450 m south of the Mercado | 26 | 14 |

| Pair | Apart | Bus lines passing by both |
|---|---|---|
| `-lat -30.0239936 -lon -51.2207305 -to-lat -30.0118938 -to-lon -51.1672722` | 5.3 km | 18, among them 40.51, 50.6, 50.8, 60.1, 60.2 |
| `-lat -30.0315170 -lon -51.2280538 -to-lat -30.0596265 -to-lon -51.2286771`, the pair the page of the buses opens with | 3.1 km | 11: 02.1, 02.11, 10.1, 10.3, 10.4, 10.41, 10.5, 10.51, 10.52, 10.7, 20.4 |
| `-lat -30.0373639 -lon -51.2280497 -to-lat -30.0670629 -to-lon -51.2357465`, the second by the Beira-Rio | 3.4 km | 9: 10.1, 10.3, 10.4, 10.41, 10.5, 10.51, 10.52, 10.7, 20.4 |

Many lines of the list have no number on the map and are shown by the
number of their relation, as `#5487488`. The pair with the most lines in
common has 45, and the twelve the list shows are all of that kind.

### Recife, on the whole of Brazil

`geoscan -suggest 15000` around the centre of Recife found 180 bus stops, at
least 400 m apart, with a bus route mapped within 200 m. The best ones have 10
to 21 lines. These are the points the demonstration used while the site
held the whole country, taken from that list on 11 November 2026 (data of 9
November):

| Point | Where | Bus lines within 200 m | Cash machines within 500 m |
|---|---|---|---|
| `-lat -8.0715077 -lon -34.8833800` | Terminal Intermunicipal Dantas Barreto, in the centre | 18 | 2 |
| `-lat -8.0635501 -lon -34.8792311` | stop 180333, in the centre | 18 | 3 |
| `-lat -8.1072140 -lon -34.9117246` | 5.0 km south of the terminal | shares 6 lines with it: 166, 167, 185, 214, 224, 229 | |
| `-lat -8.0370850 -lon -34.8703054` | 3.1 km north of stop 180333 | shares 6 lines with it | |

The map changes: `-suggest` on a newer extract may give a different list.

## Measurements

### The real file

Geofabrik's Brazil extract of 9 November 2026 (`brazil-261109.osm.pbf`) on an
Apple Silicon Mac:

| What | Result |
|---|---|
| Content | 338,597,211 nodes (5,269,992 with tags), 25,364,594 ways with 388,312,335 points, 395,113 relations with 3,367,352 members |
| `geobuild`, the whole import | 30.7 s (nodes 7.5 s, ways 23.0 s, relations 0.2 s) |
| `geobuild -verify`, re-reading everything | 14.4 s |
| Node `Find`, 5 million random ids, pages in memory | 109 ns |
| Way `Find` with its points (15.3 on average), 5 million random ids, pages in memory | 614 ns |
| Way points that refer to nodes outside the file | none |
| All store files | 6.64 GB |
| Node store | 3.61 GB: coordinates 2.71 GB, id index 0.56 GB, tags 0.34 GB |
| Way store | 2.97 GB: geometry 1.72 GB (4.4 bytes per point), tags 1.15 GB, id index and offsets 0.10 GB |
| Relation store | 59 MB: members 28 MB (8.2 bytes per member), tags 30 MB |
| `geoscan`, one point with a 15 km radius | 15.5 s (all nodes 6.3 s, tagged nodes 1.2 s, ways 7.8 s, relations 0.2 s) |
| Building the index (`geobuild -index-only`) | 14.2 s |
| The index, when it had two files | 46 MB: 136,510 cash machines, banks and bus stops in 3.3 MB (`near.spots`); 7,917 bus routes in 1,322,477 records, 42 MB (`near.transit`). `near.places` and `near.streets` came later and are not in these numbers: `geobuild` prints their sizes |
| Two points, 500 m and 200 m radii: the scan | 18.3 s |
| The same two points: the index, first use after it was built | 2.5 ms, with the same answer |

What that file knows about the things the site asks for:

| | Whole country | Within 15 km of the centre of Recife |
|---|---|---|
| Cash machines (`amenity=atm`) | 1,813 | 83, counting the banks with `atm=yes` |
| Banks that say they have a machine (`atm=yes`) | 5,310 | |
| Other banks | 7,186 | 172 |
| Bus stops | 122,203 | 4,539 |
| Bus route relations | 7,917 | 115, with 84 different line numbers |
| Lines that group their routes | 1,672 | |
| Ways with a highway tag | 7,611,953 | |

The map is far from complete for cash machines and bus lines: an answer is
"what OpenStreetMap knows" and has to be presented as such.

### Synthetic data

Taken on a 2-vCPU cloud VM (Xeon 2.1 GHz), before the real file was available,
with **synthetic** data at the then estimated scale of the Brazil extract (330
million nodes with ids up to 13.6 billion; 28 million ways with 336 million
points). They are kept for the lookups with nothing in the page cache, which
have not been measured on the real file.

| What | Result |
|---|---|
| Node `Find`, pages in memory | about 0.2 µs |
| Node `Find`, nothing in the page cache | about 100 µs mean, 209 µs p99 (three page reads) |
| Way `Find` with its points (12 on average), pages in memory | about 1.4 µs |
| Way `Find`, nothing in the page cache | 86 µs mean, 259 µs p99 |
| Import of a synthetic file with 60M nodes and 5M ways | 13.7 s (nodes 3.6 s, ways 10.1 s) |
| `geoscan` for two points on that synthetic store (60M nodes, 5M ways, 60M points) | 3.6 s (all nodes 0.75 s, ways 2.7 s) |
| Go heap during that import | under 60 MB |
| Node store at 330M nodes, without tags | 3.2 GB (2.64 GB of it coordinates) |
| Way store at 28M ways, without tags | 1.6 GB (1.51 GB of it geometry) |

During the way phase the resident memory of `geobuild` grows by the pages of
the node store it touches (616 MB in the run above). Those are file pages the
kernel can drop at any time, not heap.

The decoder and the whole pipeline were cross-checked against libosmium
(through pyosmium) on a real Monaco extract with 180,118 nodes, 27,377 ways
and 212 relations: identical ids, tags and node references; for the way
store, identical coordinates for every point of every way; for the relation
store, identical members (type, id, role, order) for every relation.

The answers of `geoscan` were compared with a second implementation written in
Python on top of pyosmium, which measures the distance to a way by walking
each segment in half-metre steps. For ten points in and around Monaco, with
radii from 75 m to 5 km, both gave the same cash machines, bus stops and bus
routes, the same count of nodes and ways in range, and distances within 5 mm.
The first comparison at 3 km disagreed on one way out of 13,722, which exposed
an error of about a metre in the distance to a segment; that calculation now
finds the nearest point on a plane and measures the distance to it on the
sphere.


## Tests

```sh
go test ./...
go test ./internal/geo/nodestore -run XXX -bench .   # NODESTORE_BENCH_NODES=330000000 for Brazil scale
go test ./internal/geo/waystore  -run XXX -bench .   # WAYSTORE_BENCH_WAYS=28000000 for Brazil scale

# Import a real file and compare every node, way and relation with the finished stores
GEO_TEST_PBF=brazil-latest.osm.pbf go test ./internal/geo/importer -run RealFile -v -timeout 2h

# On an amd64 Linux machine, run the tests as arm64 (needs qemu-user-static)
GOARCH=arm64 go test -exec qemu-aarch64-static ./...
```

The arm64 run matters: there the compiler merges a multiplication and an
addition into one instruction that rounds once, so floating-point results can
differ in their last digit from the ones on amd64. A test that compared two
distances for exact equality passed on Linux and failed on a Mac.

What the texts say of the files and of the search of streets was checked
apart from the tests, by doing what they say. Two programs in Python, kept
out of the repository, follow them and use none of the code of the project.

The first makes the files. It reads an `.osm.pbf` with nothing but zlib,
follows [docs/data-files](docs/data-files/README.md), and writes the 24
files of a data folder. For three extracts they are equal, byte for byte, to the ones
`geobuild` writes (the meta files, but for their dates): Monaco, written by
osmconvert in three blocks; Delaware, written by Osmium in a hundred blocks,
with 723,870 nodes at negative longitudes; and a file the tests make.

The second reads the files of the Monaco folder and answers next to the
server. It reads every node, way and relation; finds each record of the four
index files to agree with the stores it points to; and answers as the server
does, to the last digit of the JSON, 42 searches of streets (706 streets,
with their stretches and lengths), the 45 places of four categories and the
33 bus stops within 600 m of a point.

Each found something the texts did not say, and now do: that categories are
numbered from 1, and that the node store has to be closed, not only written,
before the first way is read.

## Limits and trade-offs

- **The directory is sized by the largest id, not by the object count.** It
  costs 4 bytes per 256 ids of id space: about 213 MB for nodes whenever ids
  reach 13.6 billion and about 22 MB for ways, for Brazil and for a single
  city alike.
- **A cold lookup reads a handful of pages**, one per column. Nodes of the
  same way usually have neighbouring ids and share those pages.
- **Ways lose their node ids.** The router joins streets by the position of
  their points instead. Two different nodes at exactly the same position,
  which mappers create by mistake now and then, become one junction.
- **Routes are for one city at a time.** The points may be up to 60 km apart
  in a straight line, and the graph is rebuilt for every request, which takes
  longer the larger the area. A route is the best one inside the area that
  was read; a fast road outside it can beat it, as happened once in 127
  routes compared in Monaco. Turns cost time, but the turns the map forbids
  are not read yet, and traffic lights, tolls and traffic are not considered:
  the travel times are as good as the assumed speeds. A graph of the whole
  country, kept on disk and searched with shortcuts, is the way to lift these
  limits.
- **The index knows six questions.** Cash machines, bus stops, bus routes,
  the places of fourteen categories and the buildings around a point, and
  those places along a line, are answered from the index; anything else
  still needs a scan, or a new kind of record in the index. What is indexed is decided in
  package `features`.
- **A building is one ring, found by its centre.** `/v1/buildings/nearby`
  leaves out the buildings the map draws as relations, with holes or in
  several pieces, and those whose centre is beyond the radius though a wall
  of them is within it. How tall each one is, the map seldom says.
- **Streets are searched by name inside a box, not across the country.** The
  index knows which streets pass through each cell and nothing of their
  names: a search reads the name of every street under the box, each from
  the tags of its way, and compares the different ones with what was typed.
  A box of 4 by 5 km over Monaco, 2,122 ways with 406 different names,
  takes 0.7 to 1 ms. A box of 0.3 degree over the centre of a large city
  may hold a hundred times as many ways (an estimate: it was not measured on
  the map of Brazil), and the first search there reads their tags from
  disk. A search with no box needs the names in a file of their own,
  sorted to be found by their words. Only `name` is compared: not the other
  names a street has (`alt_name`, `old_name`) nor its number (`ref`, as in
  BR-101).
- **The area around a line is drawn, not measured.** `/v1/corridors` draws
  on one flat sheet for the whole line, and what is near the line is measured
  on one for each place: they agree to about a hundredth of the radius at the
  latitudes of Brazil. Drawing it for a line of 36 km took 75 ms and 15 MB,
  given back when the answer is sent: it is a tool for whoever writes against
  the API, and the limit on how often a client may ask, which does not exist
  yet, matters for it first.
- **A category is one tag.** A health post tagged in another way than
  `amenity=clinic` is not a clinic here, a bank with a cash machine is a bank
  and not an `atm`, and a place mapped as a relation (a hospital with several
  buildings) is not listed. A place mapped twice, as a point and as its
  building, is listed twice.
- **Near is in a straight line.** A pharmacy 200 m away across a river is
  200 m away. And a large place is as far as its centre: a shopping centre
  whose door is at the corner may be out of a small circle.
- **Pages count places.** `next` says how many places were already given, and
  an index built again between two pages may put another place there.
- **The direction between two points trusts the map.** A route between A and
  B is said to go from A to B when its relation lists the streets near A
  before the streets near B. That holds for routes mapped one relation per
  direction, as most are; a relation that holds both directions in one list
  is reported in the order of that list. Whether the bus stops near either
  point is not checked: passing by is enough.
- **Bus lines are counted as route relations.** One line usually has one
  relation per direction; `geoscan` reports the relations and the number of
  different line numbers among them. Routes that are members of other routes
  are not followed.
- **Cash machines are the ones the map knows.** `amenity=atm`, and
  `amenity=bank` with `atm=yes`. Banks that say nothing about a machine are
  counted apart, as a hint that the answer may fall short. Places mapped as
  relations (a bank in a building with courtyards) are not listed.
- **Tags are stored as plain text**, once per object. On the Monaco extract
  `ways.tags` is almost three times the size of `ways.geom`. Replacing
  repeated keys and values (`building=yes`, `highway=residential`) by numbers
  from a dictionary is the obvious next saving.
- **`-verify` is a structural check, not a checksum.** It catches wrong
  ordering, offsets, framing and sizes; a damaged byte that still forms valid
  data goes unnoticed.
- **What was answered is counted since the program started, and only under
  `/v1`.** The counters of `/v1/metrics/requests` are in memory: a restart
  takes them back to zero. The history is the last day, a quarter of an hour
  at a time, also in memory and also gone with a restart, and a machine
  that is swapped for a new version of the site is a restart; it is of all
  the endpoints together, not of each, and leaves out the endpoints under
  `/v1/metrics`. A request is of the span it was answered in by the clock of
  the machine: a clock that is set back counts into spans already told. Of
  the pages only how many times each was opened is counted, by anybody and
  with the site's owner among them; the files of the site and the tiles of
  the map are not counted. The median
  and the 95th percentile come from classes of times and may be off by an
  eighth of their value; the sizes are of the bodies, without the headers.
- **The room on the disk is that of the data folder.** `/v1/metrics/storage`
  tells the length of each file, which is not always what the file takes on
  the disk. A map given with `-tiles` from another folder is not in it, and
  neither is the program itself. The room that is left, from
  `/v1/metrics/volume`, is known on Linux, macOS and FreeBSD only.
- **The memory told is that of the Go runtime.** `/v1/metrics/process` does
  not tell the resident memory the system counts for the process, which
  also has the pages of the data files that are in memory at the moment and
  is asked in a different way on each system.
- **The limit of use is by address, and it is the address of the
  connection.** People behind one address, as in an office, share one
  budget: 40 at once is room for several of them, not for a classroom.
  Somebody with many addresses has many budgets, and nothing here adds them
  up: the limit keeps one program from taking the machine, not a crowd of
  them. And a proxy in front of the server is to the server a single
  visitor, which is one reason there is none: the server does HTTPS itself.
  Should one come, the address has to be read from what the proxy says, and
  only from a proxy that is known. The
  pages, their files and the map have no limit, and neither has the page of
  the setup while the server sets itself up. In a container the address is
  the visitor's only where Docker passes it on, as it does on Linux for
  what comes from outside the machine; a Docker that hands every connection
  over from one address of its own makes all visitors one. That was not run.
- **A visitor is an address, for the visits too.** Several people behind
  one address are one visitor, and one person at home and at work is two. A
  program that sends the name of a browser is counted as a person; a phone
  whose name has "bot" in it, as a program. On a site without HTTPS the key
  of the visits crosses the network as it is: whoever can read the traffic
  between the owner and the server can read the counts with it, and nothing
  else. Over HTTPS it does not, as long as it is sent to the address with
  HTTPS: sent to the other one, it has crossed the network before the
  server answers with the way.
- **The certificate is somebody else's work.** The server does HTTPS and
  does not fetch or renew the certificate: a tool does, before the server
  starts, and the server is started again to take a new one. On a machine
  that is up for a few days that is no work, since a certificate is good
  for longer; on one that stays up, it is a task that comes back every
  couple of months, and a few seconds without the site each time.
- **Up to 2^32 - 1 objects per store.** Enough for any country or continent;
  the planet's nodes would need 64-bit positions.
- **Read-only.** A new extract means a new build. A build that fails or is
  interrupted writes no meta file, so its partial result cannot be opened.
- The PBF reader handles raw and zlib blocks (what current writers produce)
  and rejects LZ4/zstd/LZMA blocks and history files with a clear error.
- Memory mapping is implemented for Linux, macOS and FreeBSD. Elsewhere the
  files are read into memory, which works but is not frugal. The tests run on
  Linux on amd64 and, under emulation, on arm64; the tools were run by hand on
  macOS on arm64. Windows and FreeBSD are only compile-checked.
- **The page of the setup tells how far, not why it stopped.** A step that
  fails is marked; the message of the error stays in the terminal, because
  it names files of the machine and the address may be open to the network.
  The index and the map are shown as being done, with no bar: neither says
  how far it is.
- **The containers do not show the page of the setup yet.** `compose.yaml`
  runs `geosetup` without `-addr`; in containers the steps are read with
  `docker compose logs -f setup`, as before.

## Layout

```
update-portfolio.sh       installs a newer portfolio-geo*.zip from ~/Downloads into the project
Dockerfile                the image: the programs and go-pmtiles, no data
compose.yaml              the site in containers on this machine: setup, then server
deploy/aws                the demo on AWS: stack.yaml, and up.sh, status.sh, down.sh, visits.sh, menu.sh;
                          reminder.yaml, and reminder-on.sh, reminder-off.sh; account.sh, for the whole account,
                          and bill.sh, for what it spent
docs/data-files           from the .osm.pbf to the files of the data folder: the decoding, the phases, every file to the byte
docs/cidade-conectada     notes, in Portuguese, on a product imagined on top of this code; its first endpoints are in internal/api
cmd/geobuild              .osm.pbf -> store files
cmd/geofind               lookup and benchmark tool
cmd/geoscan               what is around a point: by reading everything, from the index, or both compared
cmd/georoute              the fastest way by car between two points
cmd/geosetup              from nothing to a folder geoserver can serve: downloads, builds, fetches the map; with -addr, shows its steps in a page meanwhile
cmd/geoserver             the site: the home page, the panel of the API, the page of what was answered, the driving game, and what the map is drawn from
cmd/geotiles              fetches the map of a region for the page, so that it needs no internet
internal/api              the endpoints under /v1 and the form all their answers have
internal/metrics          what each endpoint answered, counted in memory (requests, errors, times, bytes), and the same for each quarter of an hour of the last day; how many times each page was opened, and when last; what the program holds; the room of a volume
internal/limit            how much each visitor may ask: a budget for each address, in a table with a top
internal/visits           who came to the pages: pages and visitors for each day and mark, in a file, with no address kept
internal/geo/pbf          streaming .osm.pbf decoder (nodes, ways and relations)
internal/geo/pbf/pbftest  small .osm.pbf writer used by the tests
internal/geo/idindex      id -> position directory shared by the stores
internal/geo/recfile      length-prefixed records with sparse offsets
internal/geo/mmapfile     read-only memory-mapped files
internal/geo/tags         tag type and record format
internal/geo/nodestore    node store: writer and memory-mapped reader
internal/geo/waystore     way store: writer and memory-mapped reader
internal/geo/relstore     relation store: writer and memory-mapped reader
internal/geo/importer     one pass over the file, feeding the three stores
internal/geo/features     what an object is, from its tags: cash machine, bus stop, bus route, place of a category, building
internal/geo/corridor     what is near a line: how far a point is from it, where along it, on which side; the edge of the area
internal/geo/transit      the way a bus line takes, from the streets its relation lists
internal/geo/distance     great-circle distance, radius test, distance to a segment
internal/geo/textfold     text without case and accents, for comparing names
internal/geo/fuzzy        names typed with mistakes: which words of a name are a letter or two away from the ones typed
internal/geo/fullscan     the questions of the site answered without an index
internal/geo/nearby       the same questions answered from a grid index, the streets of an area and the buildings around a point
internal/geo/setup        what is missing in a data folder, downloaded and built: extract, stores, index, map
internal/geo/route        fastest way by car, on a graph built for each request; the roads a car may use around a point
```

The module path is the placeholder `portfolio`; change it in `go.mod` and in
the imports when the repository gets its real name.

OpenStreetMap data is © OpenStreetMap contributors and licensed under the
ODbL; a site that shows data derived from it has to say so.
