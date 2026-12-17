# DZMap

<!-- markdownlint-disable-next-line MD033 -->
<img src="logo.svg" alt="DZMap" align="right" width="300">

DZMap is a self-hosted map viewer and tile server for DayZ server admins.  
Paste coordinates from your server logs to find a location,
measure a route or mark out an event zone.
Use the same maps in [MetricZ][], Grafana dashboards
and your own admin tools through stable WebP tile and GeoJSON URLs.

* Switch between topographic maps and satellite imagery.
  Search for places and filter overlays such as
  water sources, vehicles and wildlife.
* Draw points, routes, circles and polygons.
  Save them in your browser or export them as JSON, CSV or DayZ coordinates.
* Pick from [48 maps](#map-catalog) and download only the layers you need.
  Each map is a separate OCI artifact.
  On restart, DZMap downloads only changed layers.
  Installed maps and the viewer work offline.

<!-- markdownlint-disable-next-line MD033 -->
<br clear="right"/>

![DZMap web viewer](screenshot.png)

## Download

Choose a binary from the [latest release][releases].

Arch/OS | macOS | Linux | Windows
------- | ----- | ----- | -------
**AMD64** | [darwin-amd64][] | [linux-amd64][] | [windows-amd64][]
**ARM64** | [darwin-arm64][] | [linux-arm64][] | [windows-arm64][]

<!-- markdownlint-disable-next-line MD033 -->
<details><summary>Download the latest release with curl in Bash</summary>

```shell
case "$(uname -s)" in
  Linux*) OS=linux;;
  Darwin*) OS=darwin;;
  MINGW*|MSYS*|CYGWIN*) OS=windows; EXT=.exe;;
  *) exit 1;;
esac
case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64;;
  aarch64|arm64) ARCH=arm64;;
  *) exit 1;;
esac
BIN="./dzmap$EXT"

curl -#SfLo "$BIN" \
  "https://github.com/WoozyMasta/dzmap/releases/latest/download/dzmap-$OS-$ARCH$EXT"
chmod +x "$BIN"
"$BIN" -h && "$BIN" -v
```

</details>

## Quick start

### Binary

Start with Chernarus and Livonia without a config file.

```bash
./dzmap serve --addr 127.0.0.1 chernarusplus enoch
```

Open [127.0.0.1:8080][] once the maps finish downloading.
See the [CLI reference][cli] for commands, options and examples.

### Container

```bash
docker run --rm -p 127.0.0.1:8080:8080 \
  -v dzmap:/maps \
  -e DZMAP_MAPS=chernarusplus,enoch \
  ghcr.io/woozymasta/dzmap:latest
```

> [!IMPORTANT]
> Mount a writable volume at `/maps`
> to keep downloaded maps when the container is replaced.
> Without it, each new container downloads them again.
> Set `DZMAP_MAPS` to a comma-separated list of [map IDs](#map-catalog)
> or omit it and choose maps in [Manage maps][manage].

### Linux with systemd

The [installer](install.sh) installs the latest release,
downloads the four official maps and starts DZMap on localhost
with map management disabled.
DZMap checks for map updates on startup.
Review the script first. It runs as root.

```bash
url=https://raw.githubusercontent.com/WoozyMasta/dzmap/master/install.sh
curl -fsSL "$url" | \
  DZMAP_MAPS=vanilla DZMAP_CACHE_DIR=/var/lib/dzmap DZMAP_PORT=8080 bash
```

The example shows the defaults.
Replace `vanilla` with [map IDs](#map-catalog) like `namalsk,alteria`
or set `DZMAP_MAPS=""` for all maps.
Use `DZMAP_BIN` for the binary path and `DZMAP_CONF` for the config directory.

Set any [server variables][cli] in `/etc/dzmap/.env`
after installation and apply changes with `sudo systemctl restart dzmap`.

## Manage maps

Open [Manage maps][manage] to queue downloads
or remove maps without restarting the server.
To remove a map permanently,
also remove its ID from the startup command or `DZMAP_MAPS`.

> [!WARNING]
> Anyone who can reach the server can install and remove maps by default.  
> Before exposing it publicly,
> set both `DZMAP_MANAGE_USER` and `DZMAP_MANAGE_PASSWORD` and serve over HTTPS,
> or disable management with `DZMAP_NO_MANAGE=true`.
> The viewer remains public.

## Integrations

Use these paths with your server URL.
For XYZ tiles, choose `topographic` or `satellite` as the layer.

Resource | URL path
--- | ---
Installed maps and available layers | `/api/maps`
WebP tiles | `/maps/{name}/{layer}/{z}/{x}/{y}.webp`
GeoJSON datasets | `/maps/{name}/{dataset}.geojson`

Go applications can use [mapstore][]
to download maps and read tiles and GeoJSON
from the same cache as the CLI without running a server.

## Build and publish maps

Combine tiles from [Xam][] and [iZurvive][],
slice a local image into tiles or add your own GeoJSON datasets.
Define the layers in a YAML or JSON catalog,
then build locally and publish to your own OCI registry.

```bash
./dzmap build --config maps.yaml mymap
./dzmap push --registry registry.example.com/dayz/maps mymap
```

See the [example catalog][config] and the [CLI reference][cli].

## Map catalog

Use the map ID with `dzmap serve` or `DZMAP_MAPS`.
The `vanilla` shortcut selects Chernarus, Livonia, Sakhal and Nasdara.

Download sizes are approximate and include all available layers.
Run `dzmap ls` for current sizes and layer availability.

Map | ID | Steam ID | Area (km²) | Download (MiB)
--- | --- | --- | ---: | ---:
Alteria | `alteria` | [3296994216][] | 67.1 | 49.4
Anastara | `anastara` | [2973953648][] | 104.9 | 20.0
Antoria | `antoria` | [2966495799][] | 419.4 | 28.2
Arsteinen | `arsteinen` | [2982575649][] | 235.9 | 29.7
Avalon | `avalon` | [3225634444][] | 419.4 | 12.5
Azalea | `azalea` | [2977981023][] | 419.4 | 17.4
Banov | `banov` | [2415195639][] | 235.9 | 57.4
Bitterroot | `bitterroot` | [2906823750][] | 151.0 | 61.9
Channel | `channel` | [3597294600][] | 419.4 | 40.3
Chernarus 2035 | `chernarus2035` | [1113631358][] | 419.4 | 36.3
Chernarus | `chernarusplus` | [221100][] | 235.9 | 72.9
Chiemsee | `chiemsee` | [1580589252][] | 104.9 | 42.9
Deadfall | `deadfall` | [3050117454][] | 104.9 | 33.1
Deer Isle | `deerisle` | [1602372402][] | 268.4 | 46.2
Deer Isle Experimental | `deerisleexp` | [1750506510][] | 268.4 | 46.5
Livonia | `enoch` | [221100][] | 163.8 | 65.1
Esseker | `esseker` | [2462896799][] | 163.8 | 31.0
Green County | `greencounty` | [2128098372][] | 104.9 | 54.1
Hashima | `hashima` | [2781560371][] | 26.2 | 13.0
Iztek | `iztek` | [2978912938][] | 67.1 | 27.5
Lux | `lux` | [3371742728][] | 235.9 | 20.6
Malvinas | `malvinas` | [3390173486][] | 151.0 | 4.0
Melkart | `melkart` | [2716445223][] | 419.4 | 6.4
Namalsk | `namalsk` | [2289456201][] | 163.8 | 29.0
Nasdara | `nasdara` | [3816030][] | 268.4 | 80.0
NH Chernobyl | `nhchernobyl` | [2727569951][] | 419.4 | 31.0
Novikostok | `novikostok` | [3553075906][] | 235.9 | 19.6
Nukezzone | `nukezzone` | [2828800987][] | 235.9 | 30.6
Nyheim | `nyheim` | [2633522605][] | 235.9 | 18.8
Onforin | `onforin` | [3445058656][] | 604.0 | 28.2
PNW | `pnw` | [3290318225][] | 104.9 | 45.1
Pripyat | `pripyat` | [3136720512][] | 419.4 | 71.2
Raman | `raman` | [3401182744][] | 1073.7 | 29.1
Ros | `ros` | [2390417799][] | 419.4 | 16.5
Rostow | `rostow` | [2344585107][] | 205.5 | 83.4
Sahrani | `sahrani` | [3508468461][] | 419.4 | 18.2
Sakhal | `sakhal` | [2968040][] | 235.9 | 49.5
Siberia | `siberia` | [3615434235][] | 197.3 | 22.9
Stuart Island | `stuartisland` | [1936423383][] | 26.2 | 9.4
Swans Island | `swansisland` | [2517396668][] | 4.2 | 2.0
Takistan Plus | `takistanplus` | [2563233742][] | 163.8 | 31.1
Utes | `utes` | [2241657614][] | 26.2 | 2.8
Valning | `valning` | [1880753439][] | 104.9 | 32.6
Varlind | `varlind` | [3498791414][] | 163.8 | 11.5
Vela | `vela` | [2794308565][] | 104.9 | 14.1
Vis Island | `visisland` | [3031438368][] | 419.4 | 20.2
Yiprit | `yiprit` | [2780320171][] | 419.4 | 37.6
Zagoria | `zagoria` | — | 235.9 | 66.6

Total download size for all 48 maps and layers is approximately 1.58 GiB.

## Third party

The viewer bundles [Leaflet][]
and uses map symbols from [Maki][] and [Temaki][] (CC0).

[MetricZ]: https://github.com/WoozyMasta/metricz
[releases]: https://github.com/WoozyMasta/dzmap/releases/latest
[darwin-arm64]: https://github.com/WoozyMasta/dzmap/releases/latest/download/dzmap-darwin-arm64 "MacOS arm64 file"
[darwin-amd64]: https://github.com/WoozyMasta/dzmap/releases/latest/download/dzmap-darwin-amd64 "MacOS amd64 file"
[linux-amd64]: https://github.com/WoozyMasta/dzmap/releases/latest/download/dzmap-linux-amd64 "Linux amd64 file"
[linux-arm64]: https://github.com/WoozyMasta/dzmap/releases/latest/download/dzmap-linux-arm64 "Linux arm64 file"
[windows-amd64]: https://github.com/WoozyMasta/dzmap/releases/latest/download/dzmap-windows-amd64.exe "Windows amd64 file"
[windows-arm64]: https://github.com/WoozyMasta/dzmap/releases/latest/download/dzmap-windows-arm64.exe "Windows arm64 file"
[127.0.0.1:8080]: http://127.0.0.1:8080/
[manage]: http://127.0.0.1:8080/manage/
[cli]: CLI.md
[mapstore]: https://pkg.go.dev/github.com/woozymasta/dzmap/mapstore
[Xam]: https://dayz.xam.nu
[iZurvive]: https://izurvive.com
[config]: config.yaml
[Leaflet]: https://leafletjs.com/
[Maki]: https://github.com/mapbox/maki
[Temaki]: https://github.com/rapideditor/temaki

[3296994216]: https://steamcommunity.com/sharedfiles/filedetails/?id=3296994216
[2973953648]: https://steamcommunity.com/sharedfiles/filedetails/?id=2973953648
[2966495799]: https://steamcommunity.com/sharedfiles/filedetails/?id=2966495799
[2982575649]: https://steamcommunity.com/sharedfiles/filedetails/?id=2982575649
[3225634444]: https://steamcommunity.com/sharedfiles/filedetails/?id=3225634444
[2977981023]: https://steamcommunity.com/sharedfiles/filedetails/?id=2977981023
[2415195639]: https://steamcommunity.com/sharedfiles/filedetails/?id=2415195639
[2906823750]: https://steamcommunity.com/sharedfiles/filedetails/?id=2906823750
[3597294600]: https://steamcommunity.com/sharedfiles/filedetails/?id=3597294600
[1113631358]: https://steamcommunity.com/sharedfiles/filedetails/?id=1113631358
[221100]: https://store.steampowered.com/app/221100/
[1580589252]: https://steamcommunity.com/sharedfiles/filedetails/?id=1580589252
[3050117454]: https://steamcommunity.com/sharedfiles/filedetails/?id=3050117454
[1602372402]: https://steamcommunity.com/sharedfiles/filedetails/?id=1602372402
[1750506510]: https://steamcommunity.com/sharedfiles/filedetails/?id=1750506510
[2462896799]: https://steamcommunity.com/sharedfiles/filedetails/?id=2462896799
[2128098372]: https://steamcommunity.com/sharedfiles/filedetails/?id=2128098372
[2781560371]: https://steamcommunity.com/sharedfiles/filedetails/?id=2781560371
[2978912938]: https://steamcommunity.com/sharedfiles/filedetails/?id=2978912938
[3371742728]: https://steamcommunity.com/sharedfiles/filedetails/?id=3371742728
[3390173486]: https://steamcommunity.com/sharedfiles/filedetails/?id=3390173486
[2716445223]: https://steamcommunity.com/sharedfiles/filedetails/?id=2716445223
[2289456201]: https://steamcommunity.com/sharedfiles/filedetails/?id=2289456201
[3816030]: https://store.steampowered.com/app/3816030/
[2727569951]: https://steamcommunity.com/sharedfiles/filedetails/?id=2727569951
[3553075906]: https://steamcommunity.com/sharedfiles/filedetails/?id=3553075906
[2828800987]: https://steamcommunity.com/sharedfiles/filedetails/?id=2828800987
[2633522605]: https://steamcommunity.com/sharedfiles/filedetails/?id=2633522605
[3445058656]: https://steamcommunity.com/sharedfiles/filedetails/?id=3445058656
[3290318225]: https://steamcommunity.com/sharedfiles/filedetails/?id=3290318225
[3136720512]: https://steamcommunity.com/sharedfiles/filedetails/?id=3136720512
[3401182744]: https://steamcommunity.com/sharedfiles/filedetails/?id=3401182744
[2390417799]: https://steamcommunity.com/sharedfiles/filedetails/?id=2390417799
[2344585107]: https://steamcommunity.com/sharedfiles/filedetails/?id=2344585107
[3508468461]: https://steamcommunity.com/sharedfiles/filedetails/?id=3508468461
[2968040]: https://store.steampowered.com/app/2968040/
[3615434235]: https://steamcommunity.com/sharedfiles/filedetails/?id=3615434235
[1936423383]: https://steamcommunity.com/sharedfiles/filedetails/?id=1936423383
[2517396668]: https://steamcommunity.com/sharedfiles/filedetails/?id=2517396668
[2563233742]: https://steamcommunity.com/sharedfiles/filedetails/?id=2563233742
[2241657614]: https://steamcommunity.com/sharedfiles/filedetails/?id=2241657614
[1880753439]: https://steamcommunity.com/sharedfiles/filedetails/?id=1880753439
[3498791414]: https://steamcommunity.com/sharedfiles/filedetails/?id=3498791414
[2794308565]: https://steamcommunity.com/sharedfiles/filedetails/?id=2794308565
[3031438368]: https://steamcommunity.com/sharedfiles/filedetails/?id=3031438368
[2780320171]: https://steamcommunity.com/sharedfiles/filedetails/?id=2780320171
