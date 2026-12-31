# sketchfab-cli

`sf` is a command-line client for [Sketchfab](https://sketchfab.com). It searches, downloads, uploads and manages 3D models through the official [Data API v3](https://docs.sketchfab.com/data-api/v3/), with a command structure similar to GitHub's `gh`.

This is an unofficial project. It is not affiliated with Sketchfab or Epic Games.

## Install

You need Go 1.26 or later and `make`.

```sh
git clone https://github.com/haturatu/sketchfab-cli.git
cd sketchfab-cli
make install
```

This installs the binary, man pages and shell completions under `~/.local`. Root is not required. Make sure `~/.local/bin` is in your `PATH`.

| Task | Command |
| --- | --- |
| Install for all users | `sudo make install PREFIX=/usr/local` |
| Build a package | `make install PREFIX=/usr DESTDIR="$pkgdir"` |
| Uninstall | `make uninstall` |
| Install the binary only | `go install github.com/haturatu/sketchfab-cli/cmd/sf@latest` |

A `PKGBUILD` for Arch Linux is in [`packaging/aur`](packaging/aur/PKGBUILD).

> [!NOTE]
> The Salesforce CLI also installs a command named `sf`. If you use both, install this one into a different directory with `BINDIR`.

For Zsh, add the completion directory to `fpath` before `compinit` runs:

```sh
fpath=(~/.local/share/zsh/site-functions $fpath)
```

## Log in

Searching and viewing public models works without an account. Everything else needs the API token from your [Sketchfab settings](https://sketchfab.com/settings/password).

```sh
sf auth login
sf auth login --with-token < token.txt
sf auth status
```

The token is stored in the OS keyring. If there is no keyring, `sf` asks before writing it to `~/.config/sf/auth.json` with mode `0600`. To allow this without a prompt, pass `--insecure-storage`.

You can log in to several accounts and change between them with `sf auth switch --user NAME`.

Credentials are looked up in this order:

1. `SKETCHFAB_API_TOKEN`
2. `SKETCHFAB_ACCESS_TOKEN`, an OAuth 2.0 access token
3. The active account in the keyring
4. The active account in `auth.json`

### Log in through the browser

`sf` also supports [Sketchfab Login](https://sketchfab.com/developers/oauth) (OAuth 2.0). Sketchfab only allows registered applications, and this project does not ship with a client ID. Contact Sketchfab to register your own application with these values:

| Field | Value |
| --- | --- |
| Grant type | Authorization Code |
| Redirect URI | `http://127.0.0.1:8723/callback` |

Then log in with the client ID you receive. `sf` asks for the client secret, or reads it from `SKETCHFAB_CLIENT_SECRET`.

```sh
sf auth login --web --client-id CLIENT_ID
```

The client ID is remembered, and the client secret is stored with the token. `sf` renews the login automatically when you use it in the last quarter of the token's lifetime. **An expired login cannot be renewed**, so run `sf auth login --web` again in that case.

If you registered a different redirect URI, pass it with `--redirect-uri`. It must be a loopback address with a port. On a remote machine, use `--no-browser` and forward the port over SSH.

## Search

```sh
sf search models "anime character" --rigged --downloadable
sf search models chair --license cc0 --max-faces 5000
sf search users blender
sf search collections furniture --days 31
```

## Download

```sh
sf model download MODEL_UID
sf model download MODEL_UID --format gltf --output ./assets/
sf model download MODEL_UID --blender
```

You can use a Sketchfab URL wherever a UID is expected. The formats are `glb` (default), `gltf`, `usdz` and `source`. glTF archives are extracted automatically.

Only models whose author allows downloads are available. A `.metadata.json` file with the author, license and attribution text is saved next to each model. **Check the license before you use a model**: most licenses require you to credit the author.

To download several models in parallel:

```sh
sf search models chair --downloadable --license cc0 --jq '.[].uid' |
  xargs sf model download --jobs 4 --output ./assets/
```

With `--cache`, archives are kept in `~/.cache/sf` and reused until the author updates the model.

## Upload

```sh
sf model upload model.glb
sf model upload ./gltf-export --name "My model" --tag character,anime
sf model upload model.glb --publish --wait --json uid,viewerUrl
```

**Uploads are unpublished drafts by default.** Pass `--publish` to publish a model once it is processed, or run `sf model publish MODEL_UID` later.

A directory is zipped before the upload. Use one for formats that reference separate textures, such as `.gltf` and `.obj`. MMD files (`.pmx`, `.vmd`) are not accepted by Sketchfab, so convert them to GLB first.

`--license` makes the model downloadable by others.

## Manage

```sh
sf model list
sf model view MODEL_UID --web
sf model edit MODEL_UID --name "New name" --description-file README.md
sf model edit MODEL_UID --license free-st
sf model edit MODEL_UID --shading shadeless --background-color "#202020"
sf model replace MODEL_UID model.glb
sf model status MODEL_UID --wait
sf model unpublish MODEL_UID
sf model delete MODEL_UID

sf collection create "Chairs" MODEL_UID
sf collection add COLLECTION_UID MODEL_UID
```

`sf model list` shows your own models. Use `--liked`, `--purchased`, `--user NAME` or `--org NAME` for other lists.

### Properties

| Command | What it changes |
| --- | --- |
| `sf model edit` | Name, description, tags, categories, license, price, visibility, password, age restriction, inspector, AR, comments, shading, background, orientation |
| `sf model publish`, `sf model unpublish` | Published state |
| `sf model replace` | The model file |
| `sf model extra` | The extra archive of a model |
| `sf collection edit` | Name, description, list of models |
| `sf user edit` | Display name, biography, tagline, website, location, social accounts, skills, account password |
| `sf org edit` | Display name, biography, tagline, website, location and social accounts of an organization |
| `sf asset` | Backgrounds, environments and matcaps |

List options such as `--tag` replace the whole list. Private models, passwords, AR, extra archives and custom backgrounds need a paid Sketchfab plan.

The license slugs are `by`, `by-sa`, `by-nd`, `by-nc`, `by-nc-sa`, `by-nc-nd`, `cc0`, `free-st` (Free Standard), `st` (Standard) and `ed` (Editorial). `--price` needs `st` or `ed`.

### Community

```sh
sf model like MODEL_UID
sf user follow Smithsonian
sf user followers
sf collection subscribe COLLECTION_UID
sf comment list MODEL_UID --sort -createdAt
sf comment create MODEL_UID --body "Great topology!"
```

`unlike`, `unfollow`, `unsubscribe` and `sf comment delete` undo these actions.

### Organizations

`sf org` manages organizations and their projects. For the models and assets of an organization, add `--org` to the usual commands:

```sh
sf org list
sf org project list my-team
sf model list --org my-team
sf model upload model.glb --org my-team --project PROJECT_UID
sf model edit MODEL_UID --org my-team --visibility public
sf search models chair --org my-team
sf asset list background --org my-team
```

Organization models have a visibility (`public`, `private`, `protected` or `org`) instead of a draft state. New models are visible to the organization only.

### Reference data

`sf license`, `sf category`, `sf tag` and `sf skill` show the values that other options accept:

```sh
sf license list
sf category list
```

### Other endpoints

`sf api` calls any endpoint directly:

```sh
sf api /licenses --jq '.results[].slug'
sf api /me/models --paginate
sf api /models/MODEL_UID -X PATCH -f name="New name"
```

Run `sf COMMAND --help` or `man sf-model-upload` for all options.

## Use in scripts

- On a terminal, lists are aligned tables. In a pipe, they are tab-separated values without a header.
- `--json FIELDS` prints the selected API fields, and `--json '*'` prints all of them. `--jq EXPRESSION` filters the result without needing `jq`.
- Data goes to stdout. Warnings, errors and progress go to stderr.
- `--debug` logs requests to stdout, so do not combine it with a pipe. Tokens are never logged.
- `NO_COLOR` turns colors off.

| Exit code | Meaning |
| --- | --- |
| 0 | Success |
| 1 | Error |
| 2 | Cancelled at a prompt |
| 4 | Authentication required |
| 130 | Interrupted with <kbd>Ctrl</kbd>+<kbd>C</kbd> |

To upload from GitHub Actions, add the token as a secret:

```yaml
- run: sf model upload build/model.glb --wait
  env:
    SKETCHFAB_API_TOKEN: ${{ secrets.SKETCHFAB_API_TOKEN }}
```

## Configure

Settings are stored in `~/.config/sf/config.json`. `XDG_CONFIG_HOME` and `XDG_CACHE_HOME` are respected.

```sh
sf config list
sf config set download_format gltf
```

| Key | Default | Description |
| --- | --- | --- |
| `output` | `table` | `table` or `json` |
| `prompt` | `true` | Ask questions on a terminal |
| `download_format` | `glb` | `glb`, `gltf`, `usdz` or `source` |
| `cache` | `false` | Keep downloaded archives |
| `upload.draft` | `true` | Upload as unpublished drafts |
| `oauth.client_id` | | Client ID of your OAuth application |
| `oauth.redirect_uri` | `http://127.0.0.1:8723/callback` | Its redirect URI |

## Develop

```sh
make check   # gofmt, go vet and tests
make race    # tests with the race detector
make dist    # cross-compiled archives in dist/
```

The tests use a local HTTP server. They do not contact Sketchfab or need a token.

## License

[BSD 2-Clause](LICENSE)
