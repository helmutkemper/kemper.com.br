# From the OpenStreetMap file to the data folder

How one `.osm.pbf` file, the form OpenStreetMap data travels in, becomes the
files the server answers from: what is read from it, what is written, in
which order, and what each byte of the result is.

```
                    geobuild (geosetup calls the same code)

brazil-YYMMDD.osm.pbf ─► decode ─► one pass ─┬─► nodes.*      where every node is, and the tags of those that have some
       2.1 GB            pbf       importer  ├─► ways.*       the shape of every way, already as positions, and its tags
                                             └─► relations.*  the members of every relation, and its tags
                                                     │
                                the three stores ────┴─► nearby.Build ─► near.*   what is in each cell of the map:
                                                                                  places, bus stops, bus routes, streets
```

The stores keep what the file has about every object, in a form made to be
looked up: 6.64 GB for Brazil, written in 31 seconds. The index is made from
the stores, not from the file, and keeps only where things are. The server
opens these files and never the `.osm.pbf`.

This text was checked by doing what it says. A second program, 540 lines of
Python with none of the code of the project, reads an extract and writes the
24 files by these steps. For three extracts, every file comes out equal to
the one `geobuild` writes, byte for byte (the meta files, but for their
dates). Section 11 says more. The bytes shown as examples are of one of them,
the Monaco extract the tests use (`monaco.osm.pbf`, 1,759,101 bytes: 180,118
nodes, 27,377 ways, 212 relations), and three objects of it are followed
from the file to the stores: the node 21,911,886, the way 4,230,044, which is
a piece of the Avenue Princesse Grace, and the relation 2,207,095, a bus
route.

1. [What is in an `.osm.pbf` file](#1-what-is-in-an-osmpbf-file)
2. [One reading, three phases](#2-one-reading-three-phases)
3. [What every file follows](#3-what-every-file-follows)
4. [From an id to a position: `*.dir` and `*.low`](#4-from-an-id-to-a-position-dir-and-low)
5. [The node store](#5-the-node-store)
6. [The way store](#6-the-way-store)
7. [The relation store](#7-the-relation-store)
8. [The meta files](#8-the-meta-files)
9. [The index: `near.*`](#9-the-index-near)
10. [One street, from the file to the index](#10-one-street-from-the-file-to-the-index)
11. [How the files are checked](#11-how-the-files-are-checked)
12. [Sizes and times](#12-sizes-and-times)
13. [What is left out, and what is assumed](#13-what-is-left-out-and-what-is-assumed)
14. [Making the files again](#14-making-the-files-again)

## 1. What is in an `.osm.pbf` file

### Three kinds of object

| Object | What it has | What it is on the map |
|---|---|---|
| node | an id, a latitude, a longitude, tags | a point: a corner of a street, a bus stop, a pharmacy |
| way | an id, a list of node ids, tags | a line through those nodes: a street, the outline of a building |
| relation | an id, a list of members (each a node, a way or a relation, with a role), tags | a group: a bus route is the ways it runs along and the nodes where it stops |

A tag is a key and a value, both text: `highway=primary`, `name=Avenue
Princesse Grace`. Each kind of object has its own ids: node 5 and way 5 are
different things. Every object also carries who changed it last and when
(version, time, changeset, user), which this project does not read.

### Protocol Buffers, as much of it as is needed

The file is written in Protocol Buffers. A message is a row of fields, and
each field starts with a key: the number of the field times 8, plus a number
from 0 to 5 that says how the value is written.

| The key ends in | The value is |
|---|---|
| 0 | one uvarint (see section 3) |
| 2 | a uvarint with a length, and then that many bytes: a text, another message, or a list of numbers one after the other (a "packed" list) |
| 1, 5 | 8 bytes, 4 bytes: not used by what is read here, and jumped over |

A field whose number the reader does not know is jumped over by its length.
That is how the decoder passes over what it does not want without
understanding it. Numbers that can be negative are written in zigzag (section
3). The decoder is package `pbf`, written by hand on the standard library:
`wire.go` reads a field, and nothing else knows about keys.

### The file is a row of blocks

```
4 bytes       the length of the BlobHeader that follows, highest byte first
              (the only number in all of this that is not lowest byte first)
BlobHeader    field 1  type: "OSMHeader" or "OSMData"
              field 3  datasize: the length of the Blob that follows
Blob          field 1  raw: the content as it is, or
              field 2  raw_size: the length of the content, and
              field 3  zlib_data: the content, compressed with zlib
```

The first bytes of the Monaco file:

```
00 00 00 0e                          the BlobHeader has 14 bytes
0a 09 4f 53 4d 48 65 61 64 65 72     field 1 (0a = 1 × 8 + 2), 9 bytes: "OSMHeader"
18 b9 01                             field 3 (18 = 3 × 8 + 0): 185, the Blob has 185 bytes
10 ab 01                             the Blob: field 2, raw_size 171
1a b3 01 78 9c ...                   field 3, 179 bytes of zlib data (78 9c is how zlib data starts)
```

The whole file is four blocks:

| Block | At byte | Type | In the file | Uncompressed | What it holds |
|---|---|---|---|---|---|
| 0 | 0 | OSMHeader | 185 | 171 | what a reader has to understand |
| 1 | 203 | OSMData | 1,014,625 | 2,398,213 | the 180,118 nodes |
| 2 | 1,014,845 | OSMData | 716,616 | 1,720,223 | the 27,377 ways |
| 3 | 1,731,478 | OSMData | 27,606 | 55,079 | the 212 relations |

A BlobHeader of more than 64 KiB or a Blob of more than 32 MiB is refused, as
the format says. So is content compressed with anything but zlib (the format
also allows LZMA, bzip2, LZ4 and zstd). A block of another type is jumped
over. After the announced length of the content, the decoder asks zlib for
one byte more: there must be none, and asking makes zlib check its checksum.

### The header block

The content of the first block is a `HeaderBlock`:

| Field | Monaco has |
|---|---|
| 4, required_features (several) | `OsmSchema-V0.6`, `DenseNodes` |
| 5, optional_features (several) | `Sort.Type_then_ID`, `timestamp=2016-03-05T00:26:02Z` |
| 16, writingprogram | `osmconvert 0.7T` |
| 17, source | `http://www.openstreetmap.org/api/0.6` |

A file that requires a feature other than those two is refused: that is what
"required" means. `Sort.Type_then_ID` says the file has all nodes, then all
ways, then all relations, each in ascending order of id, which is the order
the import depends on. The import neither needs the promise nor trusts it: it
checks the order as it goes (section 2). A file in order that does not say so
is imported, and one that says so and is not, is refused.

### A data block

The content of every other block is a `PrimitiveBlock`:

| Field | What it is |
|---|---|
| 1, stringtable | every text of the block, once: a message whose field 1, repeated, is one text. Objects name a text by its place in this list. Place 0 is an empty text |
| 2, primitivegroup (several) | the objects, in groups |
| 17, granularity | 100 when absent |
| 19, lat_offset; 20, lon_offset | 0 when absent |

A coordinate of the block is a whole number, and what it means is
`offset + granularity × number`, in billionths of a degree. The stores keep
degrees times ten million, a hundred times coarser, so the result is divided
by 100 and rounded to the nearest. With the usual 100 and 0, which every file
seen so far has, the number in the block is already the number stored.

A group (`PrimitiveGroup`) holds objects of one kind:

| Field | What it is |
|---|---|
| 1, nodes (several) | a node, one message each: the form nobody writes any more, read all the same |
| 2, dense | all the nodes of the group in columns |
| 3, ways (several) | a way, one message each |
| 4, relations (several) | a relation, one message each |
| 5, changesets | not read |

The first texts of the three string tables of Monaco show what shares the
table with the tags, the names of the mappers: `""`, `Scrup`, `highway`,
`crossing`, `crossing_ref`, `zebra`, ... in the block of nodes; `""`, `Davio`,
`name`, `Avenue Princesse Alice`, `lanes`, `2`, `oneway`, `yes`, ... in the
block of ways.

### Nodes: columns of differences

`DenseNodes` writes the nodes of a group as columns:

| Field | What it is |
|---|---|
| 1, id | packed list: the id of each node as the difference to the id of the node before, in zigzag |
| 8, lat; 9, lon | the same for the latitudes and the longitudes |
| 10, keys_vals | packed list of places in the string table: for each node its key, value, key, value, ... and then a 0. Empty when no node of the group has tags |
| 5, denseinfo | who and when: jumped over |

The first node is the difference to 0. The start of the columns of Monaco:

```
id          ee e4 f2 14      28      06      04
            43,823,726       40      6       4            in zigzag
            +21,911,863      +20     +3      +2
            21,911,863   21,911,883   21,911,886   21,911,888          the ids

lat         9a f4 8d a1 03   b4 10   90 13
            +437,370,125     +1,050  +1,224
            437,370,125  437,371,175  437,372,399                      43.7370125, 43.7371175, 43.7372399

lon         f0 8b e4 46      da 89 01   88 5c
            +74,220,280      +8,813     +5,892
            74,220,280   74,229,093   74,234,985                       7.4220280, 7.4229093, 7.4234985

keys_vals   00      00      02 03 04 05 00      02 03 04 05 00   ...
            none    none    highway=crossing,   the same
                            crossing_ref=zebra
```

In that block the column of ids takes 184,042 bytes, the latitudes 310,882,
the longitudes 490,487, the tags 199,568, and `denseinfo`, which is not read,
1,179,834: half of the 2,398,213 bytes of the block.

A node with coordinates beyond 90 or 180 degrees, a tag that names a text the
table does not have, or columns of different lengths stop the import with an
error that says which.

### Ways

| Field of a `Way` | What it is |
|---|---|
| 1, id | the id, as a plain uvarint |
| 2, keys; 3, vals | packed lists of places in the string table: the keys of the tags, and their values in the same order |
| 8, refs | packed list: the ids of the nodes of the way, in order, each as the difference to the one before, in zigzag |
| 4, info | who and when: jumped over |

The way 4,230,044, in 132 bytes:

```
08 9c 97 82 02                 field 1: the id, 4,230,044
12 05 02 04 06 08 17           field 2: five keys, texts 2, 4, 6, 8 and 23: name, lanes, oneway, highway, maxspeed
1a 05 60 05 07 09 18           field 3: five values, texts 96, 5, 7, 9 and 24: Avenue Princesse Grace, 2, yes, primary, 50
22 13 ...                      field 4: 19 bytes of who and when, jumped over
42 5a                          field 8: 90 bytes, the ids of 20 nodes
   b6 d3 f3 14                    43,837,878, in zigzag: +21,918,939       node 21,918,939
   9a 9e f3 eb 07                 2,105,331,482: +1,052,665,741            node 1,074,584,680
   af c6 9b fc 05                 -801,337,752                             node 273,246,928
   ...                            17 more
```

The differences are large here because the nodes of this way were made years
apart; in a way drawn in one go they are 1, 2, 3 and take a byte each.

### Relations

| Field of a `Relation` | What it is |
|---|---|
| 1, id | the id |
| 2, keys; 3, vals | the tags, as in a way |
| 8, roles_sid | packed list: for each member, the place of its role in the string table |
| 9, memids | packed list: the id of each member as the difference to the one before, in zigzag |
| 10, types | packed list: for each member 0 (a node), 1 (a way) or 2 (a relation) |
| 4, info | jumped over |

The three lists must have the same length. The relation 2,207,095, `type=route`,
`route=bus`, `ref=1`, `name=Bus 1: Monaco-Ville => Saint-Roman`, has 51
members and starts:

```
roles_sid   f9 04   f9 04   f9 04   ...     text 633 for each: the empty text, no role
memids      ae 9c 83 18        +25,192,215       node 25,192,215
            a0 e2 c3 80 0d     +1,745,385,616    node 1,770,577,831
            02                 +1                node 1,770,577,832
            04                 +2                node 1,770,577,834
types       00   00   00   00  ...               nodes: its stops come first
```

### What is not read, and how the reading is done

Not read: who changed each object and when (`info`, `denseinfo`), the box
around the data in the header, changesets. Nothing the site answers needs
them, and in the block of nodes of Monaco they are half of the bytes.

The file is never whole in memory. One goroutine reads block after block from
a buffer of 1 MiB. A pool of workers, one for each processor, takes the
blocks, each undoing the zlib and decoding into columns of numbers (ids,
latitudes, places in the string table). A single goroutine hands the objects
to the import in the order of the file, block by block; within a block, nodes
before ways before relations. The queues between them are short, so a slow
consumer slows the reader instead of filling memory, and the buffers of a
block are used again for the next ones: after the first blocks the decoder
asks for no more memory.

## 2. One reading, three phases

Package `importer` reads the file once and writes the three stores as the
objects arrive. Nothing is sorted and nothing is kept: each object is written
and forgotten. What makes that possible is the order of the file.

| Phase | Starts | Is written | Is read |
|---|---|---|---|
| nodes | with the file | `nodes.*` | |
| ways | at the first way | `ways.*` | `nodes.*`, finished and memory-mapped |
| relations | at the first relation | `relations.*` | |

1. **Before anything**, the meta files of a previous build are removed, of
   the three stores: if this import fails in its first second, no old way
   store is left looking finished beside a new node store.
2. **While nodes arrive**, each is written to the node store (section 5).
3. **At the first way**, the node store is closed, its meta file written,
   and the store opened again for reading. From then on, for every way, each
   node id is looked up in it and replaced by the position of the node
   (section 6). This is the step that changes the data most: a way stops
   being a list of ids and becomes a shape.
4. **At the first relation**, the way store is closed. Relations are written
   with the ids of their members as they are (section 7).
5. **At the end**, the relation store is closed. A file with no ways or no
   relations gets those stores all the same, empty.

What is refused, with the id of the object that broke the rule:

- a node after the first way or relation, or a way after the first relation.
  The message says what puts a file in order: `osmium sort`;
- an id that is not larger than the one before it, of the same kind: the id
  index (section 4) is written as the ids come and cannot go back;
- a negative id; more than 4,294,967,295 objects of one kind.

When the import stops for any reason, the store being written and those
after it are left without a meta file, and a set of files without its meta
file cannot be opened.

Memory does not grow with the file: each output file has a write buffer of 1
MiB, and the table that turns node ids into positions is no table in memory:
it is the node store itself, read through the page cache of the operating
system. Those are pages of a file, which the system drops when it needs the
room, and not memory of the program.

## 3. What every file follows

- **Whole numbers of a fixed size have their lowest byte first**
  (little-endian).
- **A position is a latitude and a longitude in degrees times ten million**,
  two whole numbers, as OpenStreetMap keeps them: -8.0631 degrees is
  -80,631,000. A unit is about a centimetre. The code calls them `LatE7` and
  `LonE7`, and this text the coordinate unit.
- **A uvarint** is a whole number in as few bytes as it needs: seven bits to
  a byte, the lowest seven first, and the top bit of a byte set when another
  byte follows. 86 is `56`; 300 is `ac 02`. It is the varint of Protocol
  Buffers, so the numbers of the stores are written the way the numbers of
  the source are.
- **Zigzag** turns a number that can be negative into one that cannot, and
  keeps small numbers small: 0, -1, 1, -2, 2 become 0, 1, 2, 3, 4. A number
  that is not negative is doubled; a negative one becomes twice its size,
  less one. The result is written as a uvarint.
- **A text** is its length in bytes, as a uvarint, and then its bytes, in
  UTF-8.
- **A tag record** is the tags of one object: how many they are, as a
  uvarint, and then two texts for each, the key and the value, in the order
  the source has them. There is no string table: a record is read by itself.
- **The objects of a store are in ascending order of id, and the position of
  an object is its place in that order**, 0 for the smallest id. The files
  of a store run side by side: what is at position 55 of one belongs to the
  object at position 55 of the others.
- **Each set of files has a meta file, written last** (section 8).
- **All files are memory-mapped read-only.** The process allocates nothing
  for the data; the operating system keeps the pages in use in RAM and drops
  them under pressure.

| File | One record for each | A record is | In the order of |
|---|---|---|---|
| `nodes.dir` | 256 ids of the id space | 4 bytes | id |
| `nodes.low` | node | 1 byte | id |
| `nodes.coord` | node | 8 bytes | id |
| `nodes.tagidx` | node that has tags | 16 bytes | id |
| `nodes.tags` | node that has tags | a tag record | id |
| `ways.dir`, `ways.low` | as for the nodes | | |
| `ways.offset` | 8 ways | 16 bytes | id |
| `ways.geom` | way | a length and the points | id |
| `ways.tags` | way | a length and a tag record | id |
| `relations.dir`, `relations.low` | as for the nodes | | |
| `relations.offset` | 8 relations | 16 bytes | id |
| `relations.members` | relation | a length and the members | id |
| `relations.tags` | relation | a length and a tag record | id |
| `near.spots` | cash machine, bank and bus stop | 24 bytes | cell |
| `near.places` | place of a category | 24 bytes | cell |
| `near.transit` | member of a bus route, in each cell it touches | 32 bytes | cell |
| `near.streets` | street, in each cell it touches | 8 bytes | cell |
| `near.buildings` | building | 16 bytes | cell |
| `nodes.meta.json`, `ways.meta.json`, `relations.meta.json`, `near.meta.json` | set of files | JSON | |

Two more files can be in the folder and are not of these formats: the
extract itself, which `geosetup` leaves there, and `map.pmtiles`, the picture
of the map in the PMTiles format of the Protomaps project, which no question
is answered from.

## 4. From an id to a position: `*.dir` and `*.low`

Each store needs to answer "where is the object with id N?" for ids that go
up to billions with holes everywhere. Package `idindex`, shared by the three
stores, does it with two files.

```
*.dir   4 bytes for each bucket of 256 ids (bucket 0 is ids 0 to 255), and
        4 more at the end:
        uint32   the position of the first object of the bucket, which is
                 how many objects have a smaller id; the last number is how
                 many objects there are

*.low   1 byte for each object: the low 8 bits of its id
```

**How they are written.** Ids arrive in ascending order. For each one:

1. its bucket is the id divided by 256, the remainder thrown away
   (`id >> 8`);
2. if the directory does not reach that bucket yet, it is filled up to it,
   every new entry with the number of objects written so far: the buckets in
   between are empty, and this one starts here;
3. the low byte of the id (`id & 255`) is added to `*.low`.

At the end one more entry is written, with the total: the end of the last
bucket. The first node of Monaco is 21,911,863, which is bucket 85,593 and
low byte `37`. Writing it puts 85,594 zeros in `nodes.dir`, for buckets 0 to
85,593, and `37` in `nodes.low`. Nine nodes are of that bucket, so the next
entry, written when the tenth node arrives, is 9:

```
nodes.dir, bytes 342,372 to 342,379 (entries 85,593 and 85,594)
00 00 00 00    bucket 85,593 starts at position 0
09 00 00 00    bucket 85,594 starts at position 9

nodes.low, bytes 0 to 8
37 4b 4e 50 56 5d 64 92 a1    the nine nodes of bucket 85,593: 21,911,863 (85,593 × 256 + 0x37), 21,911,883, 21,911,886, ...
```

**How they are read.** To find id N: the bucket is `N >> 8`; entries `bucket`
and `bucket + 1` of the directory give a range of positions, of at most 256;
the byte `N & 255` is looked for in that range of `*.low`, and where it is,
is the position. When it is not there, the store has no such object. Nothing
is searched but those 256 bytes at most, so the cost does not grow with the
number of objects: 109 ns for a node of Brazil. The high bits of an id are
implied by its bucket, which is why an id costs one byte instead of eight.

The other way round, from a position to its id, is for tools and scans: the
bucket is the last one whose entry is not above the position, found by a
binary search over the directory, and the id is `bucket × 256` plus the byte
at that position of `*.low`.

**What it costs.** The directory is as long as the largest id, not as the
number of objects: 4 bytes for every 256 ids there could be. The 180,118
nodes of Monaco go up to id 4,035,273,179, so `nodes.dir` has 15,762,787
entries and 63 MB, more than everything else in that folder together; for
Brazil, with 338 million nodes, it is 0.56 GB with `nodes.low`, a sixth of
the node store. A position is a `uint32`: a store holds 4,294,967,295 objects
at most.

## 5. The node store

**For each node that arrives:**

1. the position is checked to be on the Earth: within 90 and 180 degrees;
2. the id goes to the id index (section 4);
3. 8 bytes go to `nodes.coord`: the latitude, the longitude and whether the
   node has tags, in one number;
4. only if the node has tags: 16 bytes go to `nodes.tagidx`, its id and how
   long `nodes.tags` is at that moment, and then its tag record goes to
   `nodes.tags`.

Fewer than 2 nodes in 100 have tags (3,090 of 180,118 in Monaco, 5.3 million
of 338 million in Brazil): the rest are corners of streets and of buildings.
That is why the tags are apart and found by a search, and the coordinates,
which every node has, are in a column read without one.

```
nodes.coord    8 bytes for each node, one uint64:
               bit 63        1 when the node has tags
               bits 32-62    latitude  +   900,000,000   (31 bits)
               bits 0-31     longitude + 1,800,000,000   (32 bits)

nodes.tagidx   16 bytes for each node that has tags:
               bytes 0-7     the id of the node
               bytes 8-15    where its tag record starts in nodes.tags

nodes.tags     the tag records, one after the other, with nothing between
```

Adding 90 and 180 degrees makes both numbers positive, so that the latitude
fits in 31 bits and leaves one for the flag.

The node 21,911,886, a zebra crossing, is the third of the file, at position
2, and the first with tags:

```
in the file    id +3, lat +1,224, lon +5,892, and 02 03 04 05 00 in keys_vals

nodes.coord, bytes 16 to 23
69 8e b6 6f ef ae b6 cf       the number cfb6aeef 6fb68e69
                              bit 63: 1, it has tags
                              bits 32-62: 1,337,372,399 = 437,372,399 + 900,000,000      latitude 43.7372399
                              bits 0-31:  1,874,234,985 =  74,234,985 + 1,800,000,000    longitude 7.4234985

nodes.tagidx, bytes 0 to 15
4e 59 4e 01 00 00 00 00       the node 21,911,886
00 00 00 00 00 00 00 00       its tags start at byte 0 of nodes.tags

nodes.tags, bytes 0 to 36
02                                              2 tags
07 68 69 67 68 77 61 79                         "highway"
08 63 72 6f 73 73 69 6e 67                      "crossing"
0c 63 72 6f 73 73 69 6e 67 5f 72 65 66          "crossing_ref"
05 7a 65 62 72 61                               "zebra"
```

The second entry of `nodes.tagidx` is the node 21,911,888 at byte 37: where
this record ends.

**How it is read.** `Find(id)` asks the id index for the position and reads
8 bytes of `nodes.coord`. `Tags(id)` is a binary search for the id in
`nodes.tagidx`, and the flag in the coordinate lets a caller skip the search
for the nodes that have nothing to find, which are nearly all.

## 6. The way store

**For each way that arrives:**

1. **Is it closed?** When the list has two node ids or more and the last is
   the first again (the outline of a building, a roundabout), the last is
   dropped and the way is marked as closed. 24,156 of the 27,377 ways of
   Monaco are: most of what is mapped there is buildings.
2. **Each node id becomes a position.** The id is looked up in the node
   store, which is finished by now, exactly as section 4 says, and the
   latitude and longitude found take its place. An id the store does not
   have is left out, and counted: an extract cut along a border holds ways
   that reach nodes beyond it. The build says how many
   (`N node references in M ways point outside the file and were left out`).
   Monaco and the Brazil extract have none.
3. The id of the way goes to its own id index.
4. **The shape is written** to `ways.geom` and **the tags** to `ways.tags`,
   each as a record that starts with its length.
5. For the first way of every 8, where those two records start is written to
   `ways.offset`.

```
ways.offset    16 bytes for every 8 ways (positions 0 to 7, 8 to 15, ...):
               bytes 0-7     where the record of the first of the 8 starts in ways.geom
               bytes 8-15    where the record of the first of the 8 starts in ways.tags

ways.geom      for each way:
               uvarint       how many bytes the rest of the record has
               uvarint       twice the number of points, plus 1 when the way is closed
               each point    two zigzag numbers, the latitude and the longitude,
                             each as the difference to the point before; the
                             first point, as the difference to 0, 0

ways.tags      for each way:
               uvarint       how many bytes the rest of the record has
               tag record
```

The way 4,230,044 is the 56th way of the file, position 55. Its first node
id, 21,918,939, is looked up in the node store:

```
21,918,939 >> 8 = bucket 85,620; 21,918,939 & 255 = db

nodes.dir, entries 85,620 and 85,621      3a 00 00 00   3f 00 00 00      positions 58 to 62
nodes.low, bytes 58 to 62                 46 5f 69 76 db                 db is the fifth: position 62
nodes.coord, bytes 496 to 503             6b 9f b7 6f c6 59 b7 4f        latitude 437,416,134, longitude 74,304,875
```

The second, 1,074,584,680, is in bucket 4,197,596, at position 48,174:
latitude 437,417,253, longitude 74,305,038. And so on for the 20. What is
written:

```
ways.geom
56                86 bytes follow
28                40: 20 points, not closed
8c c3 93 a1 03    874,832,268, the zigzag of 437,416,134: latitude 43.7416134
d6 b5 ee 46       148,609,750, the zigzag of  74,304,875: longitude 7.4304875
be 11             2,238: 1,119 more, latitude 43.7417253
c6 02             326: 163 more, longitude 7.4305038
...               18 more points, four bytes each

ways.tags
4c                                          76 bytes follow
05                                          5 tags
04 6e 61 6d 65                              "name"
16 41 76 65 6e 75 65 20 50 72 69 6e 63      "Avenue Princesse Grace" (22 bytes)
   65 73 73 65 20 47 72 61 63 65
05 6c 61 6e 65 73      01 32                "lanes"    "2"
06 6f 6e 65 77 61 79   03 79 65 73          "oneway"   "yes"
07 68 69 67 68 77 61 79                     "highway"
07 70 72 69 6d 61 72 79                     "primary"
08 6d 61 78 73 70 65 65 64   02 35 30       "maxspeed" "50"

ways.offset, entry 6 (bytes 96 to 111), written when the way at position 48 arrived
29 06 00 00 00 00 00 00    its group starts at byte 1,577 of ways.geom
64 0a 00 00 00 00 00 00    and at byte 2,660 of ways.tags
```

Two things changed size on the way from the file. The 20 node ids took 90
bytes in the file; the 20 positions take 86 in the store: neighbouring points
of a way are metres apart, so most differences fit in two bytes each, less
than the differences between ids did. And the tags, which were ten places in
a string table, 14 bytes, are 76 bytes with their texts written out. That is
the price of reading one way without anything else: `ways.tags` is 1.15 GB
for Brazil, two thirds of what the geometry takes, and for Monaco, where
nearly every way is a building with an address, it is the larger of the two.

**How it is read.** To read the way at position p: entry `p / 8` of
`ways.offset` says where the records of its group start; `p mod 8` records
are jumped over, each by reading its length; the next one is the way's.
Position 55 is the eighth of group 6: seven lengths are read first. Offsets
are kept for one way in 8 only, which makes the file 8 times smaller for a
jump that stays inside a page or two of memory: 2 bytes for each way. (The
records and their sparse offsets are package `recfile`, shared with the
relation store. Measured on 5 million ways: groups of 16 cost 1.4 µs for a
lookup, of 8, 1.2 µs, of 4, 1.05 µs.) A way is found by its id through
`ways.dir` and `ways.low`, as a node is: 4,230,044 is bucket 16,523, whose
ways are at positions 49 to 76, and its low byte `9c` is the seventh of them.

Geometry and tags are in separate files so that drawing a street reads only
its shape, and looking for a name reads only tags.

**What the way no longer has: the ids of its nodes.** It was the purpose:
reading a way is one short read, not twenty lookups. It has a cost elsewhere:
the router cannot ask "do these two streets share a node?", and asks "do they
have a point at exactly the same position?" instead. Streets that meet share
a node in OpenStreetMap, and a bridge shares none with the road under it, so
the answer is the same.

## 7. The relation store

A relation groups other objects under a set of tags. A bus route is a
relation whose members are the ways it runs along and the nodes where it
stops; a line with two directions is usually two route relations, grouped by
a third one.

**For each relation that arrives**, its members are written as they are: the
type, the id and the role of each, in the order of the file, which for a bus
route is the order of travel. No member is looked up. A relation can name
objects the file does not have (extracts keep relations that reach beyond
their border; `geofind -relation` says which members those are) and other
relations, and making sense of the members is left to whoever reads them.

Refused: a member of a type that is not 0, 1 or 2, and a member id that is
negative or does not fit in 60 bits, which leaves room in one number for the
sign of a difference and for the type.

```
relations.offset    as ways.offset: bytes 0-7 for relations.members,
                    bytes 8-15 for relations.tags

relations.members   for each relation:
                    uvarint       how many bytes the rest of the record has
                    uvarint       how many members
                    each member   a uvarint: in its low 2 bits, the type
                                  (0 node, 1 way, 2 relation); above them,
                                  the zigzag of the difference between the id
                                  of this member and the id of the one before
                                  (for the first, the id itself)
                                  a text: the role ("stop", "platform", "")

relations.tags      as ways.tags
```

The relation 2,207,095 is at position 116: group 14, and the fifth of its
group.

```
relations.offset, entry 14 (bytes 224 to 239)
44 13 00 00 00 00 00 00    the group starts at byte 4,932 of relations.members
51 94 00 00 00 00 00 00    and at byte 37,969 of relations.tags

relations.members, from byte 5,427, after four records jumped over
90 02              272 bytes follow
33                 51 members
b8 f1 8c 60        201,537,720: type 0, a node; above the 2 bits, 50,384,430, the zigzag of +25,192,215: node 25,192,215
00                 its role: the empty text
80 89 8f 82 34     type 0; +1,745,385,616: node 1,770,577,831
00
08                 type 0; +1: node 1,770,577,832
00
...
```

In the file the roles, the ids and the types were three lists; here each
member has its three together, and a member costs 8.2 bytes on the Brazil
extract.

## 8. The meta files

Each store ends with a small JSON file, and so does the index. It is written
when everything else is flushed and closed, under another name
(`ways.meta.json.tmp`) and then renamed: it is there whole or not at all.

```json
{
  "format_version": 1,
  "bucket_shift": 8,
  "group_size": 8,
  "way_count": 27377,
  "bucket_count": 1566604,
  "max_way_id": 401050512,
  "point_count": 214699,
  "geom_size": 993790,
  "tags_size": 2813912,
  "source": "monaco.osm.pbf",
  "built_at": "2026-11-15T23:24:17Z"
}
```

| Key | What it is | In the meta file of |
|---|---|---|
| `format_version` | the version of what this text describes: 1 for the stores, 3 for the index | all |
| `bucket_shift` | 8: a bucket of the id index is 2⁸ ids | the stores |
| `group_size` | 8: one entry of `*.offset` for 8 objects | ways, relations |
| `node_count`, `way_count`, `relation_count` | how many objects | each store |
| `tagged_node_count` | how many records `nodes.tagidx` has | nodes |
| `bucket_count` | `*.dir` has this many entries and one more | the stores |
| `max_node_id`, `max_way_id`, `max_relation_id` | the largest id; -1 in an empty store | each store |
| `tag_data_size`; `geom_size`, `members_size`, `tags_size` | the length of each file of records of variable size | each store |
| `point_count`, `member_count` | the points of all ways, the members of all relations | ways, relations |
| `source` | the name of the file that was imported | the stores |
| `built_at` | when the build ended | all |

Opening a store reads only this file. It refuses a version, a bucket size or
a group size other than its own, and then checks that every other file has
exactly the length the numbers imply (`nodes.coord`: 8 × `node_count`;
`ways.offset`: 16 for every 8 ways; `ways.geom`: `geom_size`). A file cut
short by a full disk is caught there, before any answer is given from it.

## 9. The index: `near.*`

The stores answer "where is node N?" and "what is the shape of way W?". They
do not answer "what is near this point?": that would be reading every node of
the country. Package `nearby` makes the index for it, **from the stores**:
the `.osm.pbf` is not opened again, and `geobuild -index-only` makes a new
index in seconds when what is indexed changes.

### The grid

The map is cut in cells of a hundredth of a degree, about 1.1 km from south
to north, and a cell has a number:

```
row    = (latitude  +   900,000,000) / 100,000, rounded down   0 at the south pole, 17,999 the last
column = (longitude + 1,800,000,000) / 100,000, rounded down   0 at the antimeridian, 35,999 the last
cell   = row × 36,000 + column
```

A latitude of exactly 90 degrees goes in the last row, and a longitude of
exactly 180 in column 0, where -180 is. The cells of a row are consecutive
numbers, and every file of the index is sorted by cell: that is what lets a
search read a row of a box as one stretch of a file.

### What is put in it

`nearby.Build` goes through the stores three times.

**1. The nodes that have tags** (`nodes.tagidx` and `nodes.tags`, read from
start to end). The tags say what the node is (package `features`):

| The node is | When its tags have | It goes to |
|---|---|---|
| a cash machine | `amenity=atm` | `near.spots`, kind 1 |
| a bank with a cash machine | `amenity=bank` and `atm=yes` | `near.spots`, kind 2 |
| another bank | `amenity=bank` | `near.spots`, kind 3 |
| a bus stop | `highway=bus_stop`, or `public_transport=platform` with `bus=yes` | `near.spots`, with the bus stop bit |
| a place of a category | the tag of one of the 14 categories (below) | `near.places` |

Most nodes with tags are none of these and are passed over without their
position being read. For the others, `nodes.coord` gives the position, the
position gives the cell, and a record of 24 bytes is kept. A cash machine or
a bank is in both files: `near.spots` answers the older question, which also
wants to know whether a bank has a cash machine, and `near.places` answers by
category.

The categories, numbered from 1 in this order, and the tag of each:

| | | | |
|---|---|---|---|
| 1 `atm`: `amenity=atm` | 5 `clinic`: `amenity=clinic` | 9 `supermarket`: `shop=supermarket` | 13 `post_office`: `amenity=post_office` |
| 2 `bank`: `amenity=bank` | 6 `fuel`: `amenity=fuel` | 10 `lottery`: `shop=lottery` | 14 `parking`: `amenity=parking` |
| 3 `pharmacy`: `amenity=pharmacy` | 7 `restaurant`: `amenity=restaurant` | 11 `school`: `amenity=school` | |
| 4 `hospital`: `amenity=hospital` | 8 `bakery`: `shop=bakery` | 12 `police`: `amenity=police` | |

An object has one category. Its tags are read in order: the first `amenity`
that is in the list decides, and a `shop` in the list counts only when no
`amenity` does.

**2. Every way** (`ways.geom` and `ways.tags`, read from start to end), for
three things:

- a way with at least one point whose tags make it one of the things of the
  table above (a bank or a school drawn as a building) is filed as a place
  too, at the centre of the box around its points: the smallest and the
  largest of its latitudes added and halved, and the same for its
  longitudes, a half left over being dropped;
- a way with a `highway` tag and more than one point is a street, and gets
  one record in `near.streets` for every cell it passes through;
- a way with a `building` tag that does not say `no`, and more than two
  points, is a building, and gets one record in `near.buildings`: in one
  cell only, that of the centre of the box around its points, reckoned as
  for a place. A part of a building (`building:part`) is not one, and a
  building the map draws as a relation, with holes or in several pieces, is
  not filed.

**3. Every relation** (`relations.members` and `relations.tags`). A relation
with `type=route` and `route=bus` is a bus route, and each of its members is
filed:

- a member node that the node store has gets one record, in its cell, with
  its position;
- a member way that the way store has, with at least one point, gets one
  record for every cell it passes through;
- a member that is a relation, or that the stores do not have, gets none.

### The cells a way passes through

A way is filed under every cell one of its segments passes through,
including, for a closed way, the segment from its last point back to the
first. A long straight avenue crosses cells where it has no point, so the
cells of the points are not enough. For a segment from A to B (`segmentCells`):

1. B's longitude is moved a whole turn when that makes the segment shorter:
   from 179.99 to -179.99 degrees is 0.02 degree, not 359.98.
2. The southern end is called A. The rows are those from A's to B's.
3. When both ends are in one row, the cells are the columns from that of the
   western end to that of the eastern end.
4. Otherwise, for each row: the part of the segment inside the row goes from
   the latitude of A, or of the south edge of the row if that is farther
   north, to the latitude of B, or of the north edge of the row if that is
   farther south. The longitudes of the segment at those two latitudes are
   computed along it. The cells are the columns from that of the smaller
   longitude, less one, to that of the larger, plus one, and never beyond the
   columns of the two ends.
5. A column beyond the last one is the first again.

The column less and the column more of step 4 are a margin against rounding.
They make the rule of the index: a way may be filed under a cell it only
passes near, never left out of one it passes through. A candidate too many
costs one measurement when a question is asked; a cell too few would lose an
answer. Each cell is kept once for a way.

### How it is written

The records are small, 8 to 32 bytes, and there are few of them next to the
objects of the stores, so they are gathered in memory, sorted and written,
each file in one go:

```
near.streets   8 bytes for each street and cell it touches:
               bytes 0-3     the cell
               bytes 4-7     the position of the way in the way store
               in the order of the cell, then of the position

near.buildings 16 bytes for each building:
               bytes 0-3     the cell of the centre of the box around it
               bytes 4-7     the position of the way in the way store
               bytes 8-11    the latitude of that centre
               bytes 12-15   the longitude
               in the order of the cell, then of the position

near.places    24 bytes for each place of a category:
               bytes 0-3     the cell
               byte  4       the category, from 1: number N is the Nth name
                             of "categories" in near.meta.json
               byte  5       0 when the place is a node, 1 when it is a way
               bytes 6-7     zero
               bytes 8-11    the latitude (of the centre of the box around it,
               bytes 12-15   the longitude    when the place is a way)
               bytes 16-23   the id of the node or way
               in the order of the cell, then nodes before ways, then the id

near.spots     24 bytes for each cash machine, bank and bus stop: as
               near.places, except for
               byte  4       bits 0-1: 1 a cash machine, 2 a bank that says it
                             has one, 3 another bank, 0 none of them;
                             bit 2: 1 when it is a bus stop

near.transit   32 bytes for each member of a bus route and cell it touches:
               bytes 0-3     the cell
               bytes 4-7     twice the place of the member in the list of the
                             relation (0 for the first), plus 1 when the
                             member is a way
               bytes 8-15    the id of the route relation
               bytes 16-23   the id of the member node or way
               bytes 24-27   the latitude of a member node; zero for a way,
               bytes 28-31   the longitude    whose shape is in the way store
               in the order of the cell, then of the relation, then of the member
```

A street and a building are named by their position in the way store and
not by their id: a position fits in four bytes, and it is what the way store
reads without a search. A place and a member of a route keep their ids,
which is what an answer gives back. A building keeps its centre as well, so
that the buildings around a point are found, measured and put in order
without the way store, which is read only for those an answer shows.

Five records of Monaco, all of cells of row 13,373 or 13,374 (the latitudes
from 43.73 to 43.75):

```
near.places, record 170: the pharmacy Bughin, node 3,087,473,845
56 4b b2 1c                cell 481,446,742 = row 13,373 × 36,000 + column 18,742
03                         category 3: pharmacy
00                         a node
00 00
19 2b 12 1a                latitude  437,398,297
e8 d2 6c 04                longitude  74,240,744
b5 1c 07 b8 00 00 00 00    id 3,087,473,845

near.spots, record 109: the bus stop Ostende, node 2,189,614,155
56 4b b2 1c   04   00   00 00   e1 cd 11 1a   fa ed 6c 04   4b dc 82 82 00 00 00 00
the same cell; kind 4: a bus stop and no cash; a node; its position; its id

near.transit, record 204: the first member of the bus route 2,207,095
56 4b b2 1c                the same cell
00 00 00 00                member 0 of the relation, a node
77 ad 21 00 00 00 00 00    relation 2,207,095
17 67 80 01 00 00 00 00    node 25,192,215, the first id of its members in section 7
5d 0e 11 1a   e8 91 6c 04  its position, read from the node store: 43.7325405, 7.4224104

near.streets, record 2,397: the way 4,230,044
f7 d7 b2 1c                cell 481,482,743 = row 13,374 × 36,000 + column 18,743
37 00 00 00                position 55 in the way store

near.buildings, record 7,902: the building of the Croix-Rouge Monégasque, way 94,400,143
56 4b b2 1c                the cell of the pharmacy, 481,446,742
cc 1d 00 00                position 7,628 in the way store
8f ff 11 1a                latitude  437,387,151: the centre of the box around
66 dd 6c 04                longitude  74,243,430  its nine points
```

That route has 60 records in `near.transit` for its 51 members: one for each
stop, and one for each cell each of its ways passes through.

### Its meta file, and when the index is made again

`near.meta.json` is written last, like the others, and is removed first when
a build starts. It has the version of the format (4), the side of a cell
(`cell_e7`: 100,000), how many records each file has (`spot_count`,
`place_count`, `transit_count`, `street_count`, `building_count`), how many
bus routes (`route_count`), the names of the categories in the order of
their numbers, and `stores`: how many nodes, ways and relations the stores
had and when each was built.

An index is opened only with the stores it was made from, because it repeats
their positions: when the counts or the dates in `stores` are not those of
the stores in the folder, it is refused. It is also refused when the list of
categories in it is not the list the program has: adding a category to the
program is all it takes for `geosetup` to make the index again, from the
stores, without touching the `.osm.pbf`. The same happens with an index of
another version of the format: version 4 came with `near.buildings`, and a
folder that has the index of version 3 gets a new one, from the stores it
has, the first time the server or `geosetup` runs on it.

## 10. One street, from the file to the index

The way 4,230,044, put together from the sections above.

| Where | What is there | Bytes |
|---|---|---|
| `monaco.osm.pbf`, block 2 | a `Way` message: its id, ten places in the string table for its five tags, the ids of its 20 nodes as differences, who drew it | 132 |
| `ways.dir`, `ways.low` | the low byte `9c` at position 55, inside the range that entries 16,523 and 16,524 of the directory give | 1, and a share of the directory |
| `ways.offset` | nothing of its own: it is the eighth of group 6 | a share of 16 |
| `ways.geom` | its length, 20 points and not closed, and the 20 positions looked up in `nodes.dir`, `nodes.low` and `nodes.coord` | 87 |
| `ways.tags` | its length and its five tags, texts written out | 77 |
| `near.streets` | cell 481,482,743 and position 55: all its points are in one cell | 8 |

What a search by name does with it, in the other direction, is in the README
under "Streets by name": the cell brings position 55, position 55 brings the
name from `ways.tags`, and the name brings the shape from `ways.geom`.

## 11. How the files are checked

**While they are written.** Ids in ascending order, coordinates on the
Earth, tags and roles inside their string table, lists of equal length: what
is wrong stops the build, and a build that stops leaves no meta file.

**When they are opened.** Version, sizes of every file against the meta
file (section 8); for the index, the stores it belongs to (section 9).

**On request: `geobuild -verify`.** Reads every byte of the stores and the
index again and checks what the lookups rely on: ids in order in each bucket,
offsets that grow, records that end where the next begins, records of the
index sorted by cell with cells inside the grid. It is a check of structure,
not a checksum: a damaged letter inside a name still makes a valid file.
14.4 s for Brazil.

**Against another decoder.** The decoder and the whole import were compared
with libosmium, through pyosmium, on the Monaco extract: the same ids, tags
and node references for every object; for the way store, the same coordinates
for every point of every way; for the relation store, the same members (type,
id, role, order) for every relation. The test `RealFile` of package
`importer` imports any file and compares every node, way and relation of it
with what the finished stores give back:

```sh
GEO_TEST_PBF=brazil-latest.osm.pbf go test ./internal/geo/importer -run RealFile -v -timeout 2h
```

**Against this text.** Two programs in Python, kept out of the repository,
do what this text and the README say and use none of the code of the
project. The first makes the files: it reads an `.osm.pbf` with nothing but
zlib, follows sections 1 to 9, and writes the 24 files. They are equal, byte
for byte, to those of `geobuild`, the four meta files but for their dates,
for three extracts:

| Extract | Written by | Blocks | Nodes | Ways | Relations |
|---|---|---|---|---|---|
| Monaco | osmconvert | 4 | 180,118 | 27,377 | 212 |
| Delaware, in the United States: negative longitudes | Osmium | 101 | 723,870 | 73,144 | 1,644 |
| a file the tests make | package `pbftest` | 29 | 200,000 | 16,692 | 0 |

Its first run on Monaco disagreed in `ways.geom`: 24 points were missing, of
nodes in the last bucket of the node store, because the directory had not
been given its last entry before the ways were read. It is step 3 of section
2, and the reason the node store is closed, and not only written, before the
first way. The second program reads the files and answers questions next to
the server (the README tells, under "Tests").

The program compiled for arm64, run under emulation, writes the same files
as the one for amd64 for the two real extracts. It was worth trying: the
cells of a way (section 9) are the one place in the build where floating
point is used, and the two processors do not always round alike.

Not checked this way: an extract with a way that reaches a node outside the
file (none of the three has one; the tests of package `importer` make such
files), and anything of the size of a country.

## 12. Sizes and times

Monaco (`geobuild`, on a cloud machine):

| | Bytes | |
|---|---|---|
| `monaco.osm.pbf` | 1,759,101 | 4,173,686 uncompressed |
| `nodes.dir` | 63,051,148 | 15,762,787 entries: the ids go up to 4,035,273,179 |
| `nodes.low` | 180,118 | |
| `nodes.coord` | 1,440,944 | 8 × 180,118 |
| `nodes.tagidx` | 49,440 | 16 × 3,090 |
| `nodes.tags` | 226,768 | |
| `ways.dir` | 6,266,420 | 1,566,605 entries |
| `ways.low` | 27,377 | |
| `ways.offset` | 54,768 | 16 × 3,423 groups |
| `ways.geom` | 993,790 | 214,699 points: 4.6 bytes a point |
| `ways.tags` | 2,813,912 | |
| `relations.dir`, `relations.low` | 93,716 and 212 | |
| `relations.offset` | 432 | 16 × 27 groups |
| `relations.members` | 14,597 | 2,008 members |
| `relations.tags` | 62,476 | |
| `near.spots` | 4,512 | 24 × 188 |
| `near.places` | 8,088 | 24 × 337 |
| `near.transit` | 16,256 | 32 × 508, of 10 bus routes |
| `near.streets` | 28,184 | 8 × 3,523, of 2,924 streets |
| `near.buildings` | 373,424 | 16 × 23,339 |

The nodes took 0.4 s, the ways 0.03 s, the relations 0.003 s and the index
0.025 s. Without the three directories, which a small extract pays as a whole
country does, the folder is 6.3 MB for a file of 1.8 MB: the stores are three
times the size of the file they come from, for Monaco and for Brazil, and
that is the trade. The file is compressed and has to be read from its start;
the stores are not, and any object of them is two or three memory accesses
away.

Brazil (Geofabrik's extract of 9 November 2026, 2.1 GB, on an Apple Silicon
Mac):

| | |
|---|---|
| Content | 338,597,211 nodes (5,269,992 with tags), 25,364,594 ways with 388,312,335 points, 395,113 relations with 3,367,352 members |
| The import | 30.7 s: nodes 7.5 s, ways 23.0 s, relations 0.2 s |
| Node store | 3.61 GB: coordinates 2.71 GB, id index 0.56 GB, tags 0.34 GB |
| Way store | 2.97 GB: geometry 1.72 GB (4.4 bytes a point), tags 1.15 GB, id index and offsets 0.10 GB |
| Relation store | 59 MB: members 28 MB (8.2 bytes a member), tags 30 MB |
| Node ids of ways that the file does not have | none |
| `near.spots` and `near.transit` | 3.3 MB for 136,510 cash machines, banks and bus stops; 42 MB for the 1,322,477 records of 7,917 bus routes; made in 14.2 s |
| `near.places`, `near.streets` and `near.buildings` | not measured on this file: they were added to the index after these numbers were taken. `geobuild` prints their sizes |
| Reading everything again (`-verify`) | 14.4 s |

The ways take three quarters of the import because each of their 388 million
points is a lookup in the node store.

## 13. What is left out, and what is assumed

- **Who changed each object and when is not kept.** Version, time, changeset
  and user are jumped over while decoding. The stores cannot say how old a
  street is or apply a file of changes: new data is a new import.
- **A way does not keep the ids of its nodes**, only their positions
  (section 6).
- **A node of a way that the file does not have is left out of the shape**,
  and only counted. The shape of such a way has a point missing where it
  left the extract.
- **The file has to be in order**: nodes, ways, relations, each by ascending
  id. Planet files and Geofabrik extracts are; another file is refused, with
  the name of the tool that sorts it.
- **The directory of ids is as long as the largest id** (section 4): 4 bytes
  for every 256 ids of the id space, for a city and for a country alike.
- **Positions are 32 bits**: 4,294,967,295 objects of a kind at most. The
  planet has more nodes than that; a country does not.
- **Text is copied as it is**, in UTF-8, without being checked or
  normalised. Names are folded (case, accents) when they are compared, not
  when they are stored.
- **The index holds what the questions of today need**: 14 categories, bus
  stops, bus routes and streets. Another kind of place is a line in package
  `features` and a new index, made from the stores in seconds.
- **Nothing is updated in place.** Every file is written once, from start to
  end, and then only read. That is what lets them be memory-mapped and shared
  by any number of readers with no lock.

## 14. Making the files again

```sh
# The stores and the index, from a file that is already here
go run ./cmd/geobuild -in brazil-latest.osm.pbf -out data/geo -verify

# Only the index, from the stores that are there
go run ./cmd/geobuild -out data/geo -index-only

# Everything that is missing in the folder, downloading the file if need be
go run ./cmd/geosetup -data data/geo
```

`geobuild` prints what it did: how many nodes (and how many with tags), ways
(how many closed, how many points, how many node ids not found) and
relations, the time of each phase, which program wrote the file and whether
it says it is sorted, how many places of each category the index got, and the
size of every file.

Where the code is:

| Package | What it does |
|---|---|
| `internal/geo/pbf` | reads the `.osm.pbf`: blocks, zlib, Protocol Buffers by hand, objects in the order of the file |
| `internal/geo/importer` | the one reading in three phases |
| `internal/geo/idindex` | `*.dir` and `*.low` |
| `internal/geo/recfile` | records with a length, and offsets for one in 8 |
| `internal/geo/tags` | the tag record |
| `internal/geo/nodestore`, `waystore`, `relstore` | each store: `writer.go` writes it, `reader.go` reads it, `format.go` says what is in it |
| `internal/geo/features` | what an object is, from its tags |
| `internal/geo/nearby` | the index: `build.go` makes it, `grid.go` has the cells |
| `internal/geo/setup` | what `geobuild` and `geosetup` have in common |
