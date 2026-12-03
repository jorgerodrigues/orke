# orke

One install, one SQLite file.

```
go build -o orke ./cmd/orke
./orke
```

The file defaults to `orke/orke.db` under the user config directory. `-db` selects another path.
