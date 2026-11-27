# What is in this folder

Two things. `site.css` and `favicon.svg` are the look of the site, and were
written for it. Everything else is what the pages need from other projects:
the typeface, and all it takes to draw a map without the internet, except the
map tiles themselves, which are a file of their own (see the README). Each of
those pieces keeps its licence, in `licenses/`.

| Files | What | From | Licence |
|---|---|---|---|
| `site-fonts/Archivo.woff2` | Archivo 2.001, the typeface of the site: the variable font (weight and width), cut down to Latin letters, accents and punctuation with `pyftsubset` | https://github.com/Omnibus-Type/Archivo | SIL Open Font License, `licenses/archivo-OFL.txt` |
| `maplibre-gl.js`, `maplibre-gl.css` | MapLibre GL JS 5.24.1, the library that draws the map | npm package `maplibre-gl` | BSD 3-Clause, `licenses/maplibre-gl.txt` |
| `pmtiles.js` | PMTiles 4.5.0, which reads map tiles out of a single file | npm package `pmtiles` | BSD 3-Clause, `licenses/pmtiles.txt` |
| `basemap-layers.json` | the layers of the Protomaps "light" style, labels in Portuguese, generated with `@protomaps/basemaps` 5.7.2 | https://github.com/protomaps/basemaps | BSD 3-Clause, `licenses/protomaps-basemaps.md` |
| `fonts/` | Noto Sans Regular, Medium and Italic as map glyphs: only the ranges with Latin letters, accents and punctuation | https://github.com/protomaps/basemaps-assets | SIL Open Font License, `licenses/noto-sans-OFL.txt` |
| `sprites/` | the icons of the "light" style | https://github.com/protomaps/basemaps-assets, derived from https://github.com/tangrams/icons | MIT |

`basemap-layers.json` is produced by:

    import { layers, namedFlavor } from '@protomaps/basemaps';
    JSON.stringify(layers('protomaps', namedFlavor('light'), { lang: 'pt' }))
