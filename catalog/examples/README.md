# Disabled catalogue entries

These YAML files are not loaded: `catalog.Load` reads only the `.yaml`/`.yml` files sitting
directly in the catalogue directory and skips subdirectories, so anything in here is ignored.

## freedoom1.yaml, freedoom2.yaml

They take the two Freedooms out of a single torrent, one file each, and they carry the same ids as
the entries built into the binary — so while they sit in the catalogue directory they *replace*
those. That is deliberate: it is how the torrent path was demonstrated end to end.

They are parked here because their `ws=` (webseed) and `xs=` (metadata source) parameters point at
`http://127.0.0.1:34321/`, a local test server that no longer runs. Left in the catalogue they
would shadow two working built-in entries with two that hang on `looking for the torrent metadata`.

To put them back to work:

1. Host `freedoom.torrent` and the `Freedoom/` directory holding the two wads on an HTTP server
   that supports Range requests and is reachable from wherever broom runs.
2. Replace `127.0.0.1:34321` in both files with that host.
3. Move the two files back up into `catalog/`.

Two things worth remembering before doing that, both measured rather than assumed:

- `xs=` is not optional. A magnet carries only the infohash; the file list and the piece hashes
  normally come from a peer (BEP 9), and a webseed alone cannot supply them. Without `xs=` the
  install sits on `looking for the torrent metadata` and the server never receives a request.
- With the default 64 MiB request window the neighbouring file is partly downloaded too (10.85 MiB
  of it, measured). `TORRENT_WEBSEED_REQUEST_CHUNK_SIZE=1048576` brings that down to 0.54 MiB; it
  has to be set in the environment, because the library reads it when it initialises the package.
