<p align="center"><img src="packaging/flatpak/icon.svg" width="128" height="128" alt="A broom, the icon of the project"></p>

# broom

A launcher and store for [UZDoom](https://github.com/UZDoom/UZDoom) games and mods, in the terminal
and with a graphical shelf. The project's page is
[corzani.github.io/broom](https://corzani.github.io/broom/).

![The graphical shelf, with the covers of Freedoom Phase 1 and Phase 2](packaging/pages/shelf.webp)

Every game is described by a small YAML file. broom downloads what the game needs, checks it
against the sha256 written in that file, installs it, and starts the engine with the right command
line. Each game keeps its own saves and screenshots.

- **Checked downloads.** Every file a game downloads is pinned by sha256. One that does not match is
  refused.
- **HTTP and torrents.** Interrupted HTTP downloads resume, and from a torrent only the files a game
  asks for are selected.
- **Freedoom downloaded for you.** The terminal interface fetches it when it is missing. Commercial
  IWADs you already own can be found on your disk and copied in with `broom iwad --import`.
- **Two interfaces.** `broom` runs in the terminal and has a command for scripts and shortcuts;
  `broom-gui` is an optional graphical shelf.

broom is developed and used on Linux. It also compiles for Windows and macOS, but those builds are
untested.

## Install

### Flatpak

On Linux this is the easy way: UZDoom is included and updates arrive with those of your other apps.

```sh
flatpak install --user https://corzani.github.io/broom/io.github.corzani.Broom.flatpakref
```

The menu opens the graphical shelf. The terminal interface and every command are there too:

```sh
flatpak run io.github.corzani.Broom
flatpak run io.github.corzani.Broom list
```

This copy keeps to itself: its games, saves and catalogue are under
`~/.var/app/io.github.corzani.Broom/`, apart from those of a broom installed another way. It can
read Steam's folders, to import IWADs, and no others of yours, so a `file://` address needs
`flatpak override --user --filesystem=FOLDER:ro io.github.corzani.Broom` first. Shortcuts in the
applications menu do not work from it.

### Programs

Each [release](https://github.com/corzani/broom/releases) also has `broom` alone for Linux, Windows
and macOS. It needs UZDoom installed separately.

### From source

You need [Go](https://go.dev/dl/) 1.26.12 or newer, and UZDoom: either `uzdoom` on your `PATH`, or
the Flatpak, which broom finds by itself:

```sh
flatpak install flathub org.zdoom.UZDoom
```

Then:

```sh
git clone https://github.com/corzani/broom.git
cd broom
make install    # builds broom and copies it to ~/.local/bin
```

`make install PREFIX=/somewhere` puts it in `/somewhere/bin` instead.

## Use

Fetch the catalogue once, then open broom:

```sh
broom catalog --update
broom
```

The library lists the games you have installed. Press `s` to find the others: type part of a name
and press `enter` to install one.

| Key | |
|---|---|
| `s` | find a game to install |
| `enter` | play |
| `i` | install again, for example after its entry changed |
| `v` | check the installed files |
| `d` | delete |
| `c` | add a shortcut to the applications menu |
| `r` | reload the catalogue |
| `q` | quit |

The same things can be done without the interface, using the id that `broom list` prints:

```sh
broom list
broom install ID
broom play ID
broom cmdline ID              # print the engine's command line without running it
broom iwad                    # which IWADs the catalogue needs, and whether you have them
broom iwad --download         # download Freedoom, which most of the catalogue runs on
```

`broom help` lists every command. If UZDoom is somewhere unusual, pass `--engine PATH`.

### Torrents and sharing

broom does not upload what it downloads. To share the torrents you install, for as long as broom is
open, start it with `broom tui --seed`. Share only what its licence lets you redistribute.

Downloading from a torrent shows your IP address to the other peers either way.

## The graphical shelf

`broom-gui` shows the same games as a wall of covers. It is a separate program because it uses
OpenGL, which needs a C and C++ compiler and the development headers for libGL and X11.

Covers are there before a game is installed: they come with the catalogue. For an entry of your own,
put the picture beside it, in `covers/<id>.png` or `.jpg`.

```sh
make gui
./broom-gui               # full screen
./broom-gui --windowed
```

Arrows move, `enter` opens a game and then installs or plays it, `s` searches, `esc` goes back.

![The page of a game, with its cover, the start button and where it is installed](packaging/pages/detail.webp)

The artwork in these pictures is by the [Freedoom project](https://freedoom.github.io/), under the
BSD licence.

## The catalogue

Freedoom Phase 1 and Phase 2 are built in, and the published catalogue adds:

- [The Adventures of Square](http://adventuresofsquare.com) by BigBrik Games, under
  [CC BY-NC 4.0](https://creativecommons.org/licenses/by-nc/4.0/);
- [REKKR](https://www.gamers.org/pub/idgames/levels/doom/megawads/rekkr.txt) by Revae, under
  [CC BY-NC 4.0](https://creativecommons.org/licenses/by-nc/4.0/);
- [Urban Brawl: Action Doom 2](https://www.gamers.org/pub/idgames/levels/doom2/Ports/a-c/action2.txt)
  by Stephen "Scuba" Browning, free to share and never to sell.

None of them needs a file from the original Doom. A game goes in when its licence or its author
allows it, and its files have an address that lasts.

### Adding a game

Put a YAML file in `~/.config/broom/catalog/`, creating the folder if it is not there. Your own
files win over the downloaded catalogue when two entries share an id.

```yaml
id: 7f3a9c2e41b0          # from `broom newid`; never change it afterwards
name: Example Megawad
author: Somebody
description: |
  Thirty-two maps for Doom II.
files:
  - url: https://example.com/mega.zip
    sha256: "0000000000000000000000000000000000000000000000000000000000000000"
    load: [mega.wad]      # what to take out of the archive
command:
  - [-iwad, doom2]        # or freedoom2, or a file of the game itself
  - [-file, mega.wad]
```

`broom validate` checks your files and reports everything wrong with them. The entries in
[`catalog/examples/`](catalog/examples) are working examples.

To propose a game for the published catalogue, add its file to `catalog/`, run `make bundle` to
rebuild `catalog.yaml`, and open a pull request. The files must be downloadable from a public
address that does not expire, which rules out ModDB's mirror links.

## Where things are kept

| | |
|---|---|
| `~/.config/broom/catalog/` | your own game files |
| `~/.local/share/broom/games/` | installed games, with their saves and screenshots |
| `~/.local/share/broom/shared/` | IWADs |
| `~/.cache/broom/` | downloads and the published catalogue; safe to delete |

These are the Linux paths, and they follow the `XDG_*` variables when those are set.

## Development

```sh
make check    # formatting, vet, tests, and whether catalog.yaml is up to date
make help     # every target
```

`make check` covers `broom-gui` too, so it needs the same compilers and headers.

### Releasing

Merge `master` into `release` and push it:

```sh
git switch release && git merge master && git push && git switch master
```

When every check passes, the CI raises the minor version, tags it, publishes the release and puts
the signed Flatpak archive on GitHub Pages. Afterwards bring the version back to `master` with
`git fetch && git merge --ff-only origin/release && git push`. The key is the `FLATPAK_GPG_KEY`
secret; its public half is `packaging/flatpak/broom-repo.gpg`.

A change to `packaging/pages` goes online by itself from `master`, without a release.

## Licence

broom is released under the [MIT licence](LICENSE), as is and without warranty. The Inter fonts in
`internal/gui/fonts` are under the [SIL Open Font License](internal/gui/fonts/LICENSE.txt).

The Flatpak includes [UZDoom](https://github.com/UZDoom/UZDoom) as built by Flathub, a separate
program under the GPL 3.

broom does not include any game. The games in the catalogue belong to their authors and are
downloaded from the addresses in each entry.
