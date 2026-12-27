#!/bin/sh
# Writes world.json, the land, countries and country outlines the stand-in shows, from the app's own map data.
# Run it again only when data/built/geomap.pdat or geoshapes.pdat changes. It needs Go and no network.
# PREEN_REPO names the repository when this script is not inside it.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
repo=${PREEN_REPO:-$(cd "$here/../../.." && pwd)}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/go.mod" <<MOD
module world

go 1.27

require github.com/iRavenIO/preen/core v0.0.0

replace github.com/iRavenIO/preen/core => $repo/core
MOD
cp "$repo/core/go.sum" "$tmp/go.sum"
cat > "$tmp/main.go" <<'GO'
package main

import (
	"encoding/json"
	"log"
	"os"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/geo"
)

func body(path, kind string) []byte {
	raw, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	_, b, err := datafile.DecodeRaw(raw, kind, datafile.TrustedKey(), "99.0.0")
	if err != nil {
		log.Fatal(err)
	}
	return b
}

func degrees(p geo.Point) (float64, float64) { return float64(p.Lon) / 100, float64(p.Lat) / 100 }

func main() {
	m, err := geo.ParseGeoMap(body(os.Args[1]+"/geomap.pdat", datafile.GeoMapKind))
	if err != nil {
		log.Fatal(err)
	}
	s, err := geo.ParseShapes(body(os.Args[1]+"/geoshapes.pdat", datafile.GeoShapesKind))
	if err != nil {
		log.Fatal(err)
	}
	countries, land, shapes := [][]any{}, [][][2]float64{}, map[string][][]float64{}
	for _, c := range m.Countries {
		lon, lat := degrees(c.Dot)
		countries = append(countries, []any{c.Code, c.Name, lon, lat})
	}
	for _, ring := range m.Land {
		r := [][2]float64{}
		for _, p := range ring {
			lon, lat := degrees(p)
			r = append(r, [2]float64{lon, lat})
		}
		land = append(land, r)
	}
	for _, code := range s.Codes() {
		for _, ring := range s.Rings(code) {
			r := []float64{}
			for _, p := range ring {
				lon, lat := degrees(p)
				r = append(r, lon, lat)
			}
			shapes[code] = append(shapes[code], r)
		}
	}
	err = json.NewEncoder(os.Stdout).Encode(map[string]any{"countries": countries, "land": land, "shapes": shapes})
	if err != nil {
		log.Fatal(err)
	}
}
GO
(cd "$tmp" && GOPROXY=off GOFLAGS=-mod=mod GOWORK=off go run . "$repo/data/built") > "$tmp/world.json"
mv "$tmp/world.json" "$here/world.json"
ls -l "$here/world.json"
