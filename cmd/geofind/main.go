// Command geofind looks nodes, ways and relations up in the stores built by
// geobuild.
//
//	geofind -data data/geo -id 240109189       print one node and its tags
//	geofind -data data/geo -way 4097656        print one way, its points and tags
//	geofind -data data/geo -relation 2207095   print one relation, its tags and members
//	geofind -data data/geo -bench 5000000      time random lookups
package main

import (
	"flag"
	"fmt"
	"math/rand"
	"os"
	"sort"
	"strings"
	"time"

	"portfolio/internal/geo/features"
	"portfolio/internal/geo/nodestore"
	"portfolio/internal/geo/relstore"
	"portfolio/internal/geo/waystore"
)

func main() {
	dataDir := flag.String("data", "", "directory holding the store files")
	nodeID := flag.Int64("id", -1, "node id to look up")
	wayID := flag.Int64("way", -1, "way id to look up")
	relationID := flag.Int64("relation", -1, "relation id to look up")
	benchLookups := flag.Int("bench", 0, "number of random lookups to time, for nodes and for ways")
	verify := flag.Bool("verify", false, "check the consistency of the stores")
	flag.Parse()

	if *dataDir == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*dataDir, *nodeID, *wayID, *relationID, *benchLookups, *verify); err != nil {
		fmt.Fprintln(os.Stderr, "geofind:", err)
		os.Exit(1)
	}
}

func run(dataDir string, nodeID, wayID, relationID int64, benchLookups int, verify bool) error {
	nodes, err := nodestore.Open(dataDir)
	if err != nil {
		return err
	}
	defer nodes.Close()
	ways, err := waystore.Open(dataDir)
	if err != nil {
		return err
	}
	defer ways.Close()
	relations, err := relstore.Open(dataDir)
	if err != nil {
		return err
	}
	defer relations.Close()

	fmt.Printf("nodes:     %d (%d with tags), largest id %d\n", nodes.Len(), nodes.TaggedLen(), nodes.MaxID())
	fmt.Printf("ways:      %d with %d points, largest id %d\n", ways.Len(), ways.PointCount(), ways.MaxID())
	fmt.Printf("relations: %d with %d members, largest id %d\n", relations.Len(), relations.MemberCount(), relations.MaxID())
	fmt.Printf("source: %q\n", nodes.Source())

	if verify {
		started := time.Now()
		if err := nodes.Verify(); err != nil {
			return err
		}
		if err := ways.Verify(); err != nil {
			return err
		}
		if err := relations.Verify(); err != nil {
			return err
		}
		fmt.Printf("stores verified in %s\n", time.Since(started).Round(time.Millisecond))
	}
	if nodeID >= 0 {
		if err := printNode(nodes, nodeID); err != nil {
			return err
		}
	}
	if wayID >= 0 {
		if err := printWay(ways, wayID); err != nil {
			return err
		}
	}
	if relationID >= 0 {
		if err := printRelation(nodes, ways, relations, relationID); err != nil {
			return err
		}
	}
	if benchLookups > 0 {
		benchmarkNodes(nodes, benchLookups)
		if err := benchmarkWays(ways, benchLookups); err != nil {
			return err
		}
	}
	return nil
}

func printNode(nodes *nodestore.Store, id int64) error {
	started := time.Now()
	node, found := nodes.Find(id)
	elapsed := time.Since(started)
	if !found {
		fmt.Printf("node %d: not found (%s)\n", id, elapsed)
		return nil
	}
	fmt.Printf("node %d: lat %.7f lon %.7f (%s)\n", node.ID, node.Lat(), node.Lon(), elapsed)
	if !node.HasTags {
		return nil
	}
	nodeTags, err := nodes.Tags(id)
	if err != nil {
		return err
	}
	for _, tag := range nodeTags {
		fmt.Printf("  %s = %s\n", tag.Key, tag.Value)
	}
	return nil
}

func printWay(ways *waystore.Store, id int64) error {
	started := time.Now()
	way, found, err := ways.Find(id, nil)
	elapsed := time.Since(started)
	if err != nil {
		return err
	}
	if !found {
		fmt.Printf("way %d: not found (%s)\n", id, elapsed)
		return nil
	}
	shape := "open"
	if way.Closed {
		shape = "closed"
	}
	fmt.Printf("way %d: %d points, %s (%s)\n", way.ID, len(way.Points), shape, elapsed)
	wayTags, err := ways.Tags(id)
	if err != nil {
		return err
	}
	for _, tag := range wayTags {
		fmt.Printf("  %s = %s\n", tag.Key, tag.Value)
	}
	const shown = 8
	for i, point := range way.Points {
		if i == shown && len(way.Points) > shown+1 {
			fmt.Printf("  ... %d more points\n", len(way.Points)-shown-1)
			point = way.Points[len(way.Points)-1]
			fmt.Printf("  %.7f, %.7f\n", point.Lat(), point.Lon())
			break
		}
		fmt.Printf("  %.7f, %.7f\n", point.Lat(), point.Lon())
	}
	return nil
}

// printRelation prints a relation, its tags and its members. Each member is
// looked up in the store of its type, to show its name and whether the file
// holds it: an extract keeps relations that reach beyond its border.
func printRelation(nodes *nodestore.Store, ways *waystore.Store, relations *relstore.Store, id int64) error {
	started := time.Now()
	relation, found, err := relations.Find(id, nil)
	elapsed := time.Since(started)
	if err != nil {
		return err
	}
	if !found {
		fmt.Printf("relation %d: not found (%s)\n", id, elapsed)
		return nil
	}
	fmt.Printf("relation %d: %d members (%s)\n", relation.ID, len(relation.Members), elapsed)
	relationTags, err := relations.Tags(id)
	if err != nil {
		return err
	}
	for _, tag := range relationTags {
		fmt.Printf("  %s = %s\n", tag.Key, tag.Value)
	}

	const shown = 40
	missing := 0
	for i, member := range relation.Members {
		var memberTags []relstore.Tag
		present := false
		switch member.Type {
		case relstore.MemberNode:
			var node nodestore.Node
			if node, present = nodes.Find(member.ID); present && node.HasTags {
				if memberTags, err = nodes.Tags(member.ID); err != nil {
					return err
				}
			}
		case relstore.MemberWay:
			if _, present = ways.Position(member.ID); present {
				if memberTags, err = ways.Tags(member.ID); err != nil {
					return err
				}
			}
		case relstore.MemberRelation:
			if _, present = relations.Position(member.ID); present {
				if memberTags, err = relations.Tags(member.ID); err != nil {
					return err
				}
			}
		}
		if !present {
			missing++
		}
		if i >= shown {
			continue
		}
		note := features.Get(memberTags, "name")
		if !present {
			note = "(not in this file)"
		}
		fmt.Println(strings.TrimRight(fmt.Sprintf("  %-8s %-12d %-22s %s", member.Type, member.ID, member.Role, note), " "))
	}
	if len(relation.Members) > shown {
		fmt.Printf("  ... %d more members\n", len(relation.Members)-shown)
	}
	if missing > 0 {
		fmt.Printf("  %d of the %d members are not in this file\n", missing, len(relation.Members))
	}
	return nil
}

// benchmarkNodes times lookups of existing node ids picked at random
// positions, so that consecutive lookups share no memory page.
//
// Picking the ids already pulls their pages into memory, which means the
// figures describe a warm page cache. A lookup whose pages are not in memory
// additionally waits for up to three page reads (directory, low bytes,
// coordinate).
func benchmarkNodes(nodes *nodestore.Store, lookups int) {
	if nodes.Len() == 0 {
		fmt.Println("no nodes: nothing to benchmark")
		return
	}
	random := rand.New(rand.NewSource(1))
	ids := make([]int64, lookups)
	for i := range ids {
		node, _ := nodes.At(random.Intn(nodes.Len()))
		ids[i] = node.ID
	}
	random.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })

	missing := 0
	started := time.Now()
	for _, id := range ids {
		if _, found := nodes.Find(id); !found {
			missing++
		}
	}
	elapsed := time.Since(started)

	samples := sample(random, ids, func(id int64) { nodes.Find(id) })
	fmt.Printf("nodes: %d random lookups of existing ids (%d not found)\n", lookups, missing)
	report(elapsed, lookups, samples)
}

// benchmarkWays does the same for ways. A way lookup also decodes the way's
// points, so its cost grows with the length of the way.
func benchmarkWays(ways *waystore.Store, lookups int) error {
	if ways.Len() == 0 {
		fmt.Println("no ways: nothing to benchmark")
		return nil
	}
	random := rand.New(rand.NewSource(2))
	ids := make([]int64, lookups)
	var buffer []waystore.Point
	for i := range ids {
		way, _, err := ways.At(random.Intn(ways.Len()), buffer[:0])
		if err != nil {
			return err
		}
		ids[i], buffer = way.ID, way.Points
	}
	random.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })

	missing, points := 0, 0
	started := time.Now()
	for _, id := range ids {
		way, found, _ := ways.Find(id, buffer[:0])
		if !found {
			missing++
		}
		buffer = way.Points
		points += len(way.Points)
	}
	elapsed := time.Since(started)

	samples := sample(random, ids, func(id int64) {
		way, _, _ := ways.Find(id, buffer[:0])
		buffer = way.Points
	})
	fmt.Printf("ways: %d random lookups of existing ids (%d not found), %.1f points per way\n",
		lookups, missing, float64(points)/float64(lookups))
	report(elapsed, lookups, samples)
	return nil
}

// sample times individual lookups, which shows the spread at the price of
// including the two clock readings in every measurement.
func sample(random *rand.Rand, ids []int64, lookup func(id int64)) []time.Duration {
	samples := make([]time.Duration, min(len(ids), 200_000))
	for i := range samples {
		id := ids[random.Intn(len(ids))]
		begin := time.Now()
		lookup(id)
		samples[i] = time.Since(begin)
	}
	sort.Slice(samples, func(a, b int) bool { return samples[a] < samples[b] })
	return samples
}

func report(elapsed time.Duration, lookups int, samples []time.Duration) {
	fmt.Printf("  mean: %.0f ns per lookup, pages already in memory\n", float64(elapsed.Nanoseconds())/float64(lookups))
	fmt.Printf("  single lookups, clock readings included: median %s, p99 %s, max %s\n",
		samples[len(samples)/2], samples[len(samples)*99/100], samples[len(samples)-1])
}
