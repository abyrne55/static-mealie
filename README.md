# static-mealie

A CLI tool that generates a ready-to-deploy static HTML website full of recipes from your [Mealie](https://mealie.io) instance. Great for sharing your recipes with the world without directly exposing Mealie itself to the internet. Inspired by [iamkirkbater/mealie-markdown-exporter](https://github.com/iamkirkbater/mealie-markdown-exporter).

Check out the **[live demo site](https://abyrne55.github.io/static-mealie/)**!

## Features

This simple Golang tool fetches all recipes (including images and notes) from your Mealie instance via its API, renders each one into multiple formats, generates a listing page and XML sitemap, and writes everything to a directory ready for any static web server.

- Produces completely static websites composed of…
  - …HTML+CSS for your human friends
  - …XML for search engines
  - …Markdown and JSON-LD for parsers (e.g., Mealie's import-recipe-from-URL tool), AI agents, and everyone else
  - …a compact, pre-grouped `recipe.json` for dashboards and e-ink displays (e.g., a custom [TRMNL](https://trmnl.com) plugin)
  - …not a single line of Javascript or CGI/server-side scripts
- Generated sites are responsive/mobile-friendly, lightweight, and support dark mode
- Easy to run as a cron job or one-shot quadlet/systemd service
- Written in pure Go with no cgo, and only two third-party modules (`golang.org/x/image` for fonts and `go-qr` for QR codes), both used for `recipe.png`
- Containerized atop a [Project Hummingbird](https://hummingbird-project.io/) static base image and rebuilt/pushed to GHCR daily (read: pretty darn secure / unlikely to contain CVEs)

## Quick Start

### Via `mockmealie`

This repo includes a [basic tool](#mealie-api-mocking-tool) for mocking up a Mealie API that you can use to test drive `mealie-static`.

```sh
# Clone this repo
git clone https://github.com/abyrne55/static-mealie.git
cd static-mealie

# Mock up a Mealie API
go run ./cmd/mockmealie --port 8181 &

# Run mealie-static and preview the output
go run . --mealie-url http://localhost:8181 --mealie-token my-fake-token
ls output

# Spin up any basic web server
python3 -m http.server 8282 --directory ./output
```

Once your web server is up, point your browser at `http://127.0.0.1:8282`. You should see a page resembling the [demo site](https://abyrne55.github.io/static-mealie/).

### Via Podman and `demo.mealie.io`

The Mealie devs helpfully host an open-to-the-public demo server at [demo.mealie.io](https://demo.mealie.io) that we can use for testing out this repo's container image.

```sh
# Log in to demo.mealie.io and store the JWT as a Podman secret
curl -sf -X POST 'https://demo.mealie.io/api/auth/token' \
  -d 'username=changeme@example.com&password=MyPassword' \
  | grep -o '"access_token":"[^"]*"' | cut -d'"' -f4 \
  | podman secret create static-mealie-token -

# Generate the site into a Podman volume
podman volume create static-mealie-output
podman run --rmi \
  -v static-mealie-output:/output \
  --secret static-mealie-token \
  -e SM_MEALIE_URL=https://demo.mealie.io \
  ghcr.io/abyrne55/static-mealie:main

# Serve it
podman run -d --rmi --name recipes-httpd \
  -v static-mealie-output:/usr/local/apache2/htdocs/:ro \
  --publish 8282:8080 \
  quay.io/hummingbird/httpd:latest

# Open it in your browser (on macOS, replace "xdg-open" with just "open")
xdg-open "http://127.0.0.1:8282/" 

# Clean up
read -p "Press Enter to stop demo and clean up" \
  && podman rm -f recipes-httpd \
  && podman volume rm static-mealie-output \
  && podman secret rm static-mealie-token
```

> [!TIP]
> If zero recipes appear, check whether [demo.mealie.io](https://demo.mealie.io) currently has any recipes — the demo site is regularly wiped and may be empty. If it is, [import](https://demo.mealie.io/g/home/r/create/url) a recipe or two ([cacio e pepe](https://cooking.nytimes.com/recipes/1020729-vegan-cacio-e-pepe), perhaps?) and try the commands above again.

## Installation

Install directly into your `$GOBIN`:

```sh
go install github.com/abyrne55/static-mealie@latest
static-mealie --help
```

Or manually clone and build from source:

```sh
git clone https://github.com/abyrne55/static-mealie.git
cd static-mealie
go build
./static-mealie --help
```

Or just use the container image (see this [note](#container-volume-permissions) on permissions):

```sh
podman run --rm ghcr.io/abyrne55/static-mealie:main --help
```

## Usage

For basic use, all you need is a Mealie instance with some recipes in it and an [API token](https://docs.mealie.io/documentation/getting-started/api-usage/) for said instance.

```sh
static-mealie --mealie-url http://my-mealie-instance --mealie-token my-secret-token
# website will be written to ./output/ by default
```

You should try to avoid exposing your API token in your shell history, of course, so consider reading it from a file. See also *[Providing an API Token](#providing-an-api-token)* below

```sh
static-mealie --mealie-url http://my-mealie-instance --mealie-token file:///path/to/token
```

If you plan on publishing your recipes to the internet, try these output control flags.

```sh
static-mealie --mealie-url http://my-mealie-instance \
  --mealie-token file:///path/to/token \
  --out-title "Family Cookbook" \
  --out-base-url https://example.com/cookbook/
```

If you want to use static-mealie as a cron job, you might find `--clean-slate` helpful. This flag causes `static-mealie` to effectively run `rm -rf /your_output_dir/*` before writing, clearing away any recipes that may have been deleted from your Mealie instance and would have otherwise hung around your static website. Just be sure to carefully set `--out-dir`/`$SM_OUT_DIR` to a folder that you don't mind being deleted.

```sh
static-mealie --mealie-url http://my-mealie-instance \
  --mealie-token file:///path/to/token \
  --out-dir /var/www/html/ \
  --clean-slate
```

## Configuration

| CLI Flag         | Env. Var.         | Description                                                                                                         | Default      |
| ---------------- | ----------------- | ------------------------------------------------------------------------------------------------------------------- | ------------ |
| `--mealie-url`   | `SM_MEALIE_URL`   | Mealie base URL                                                                                                     | *(required)* |
| `--mealie-token` | `SM_MEALIE_TOKEN` | API token or `file:///path`                                                                                         | *(required)* |
| `--out-dir`      | `SM_OUT_DIR`      | Output directory                                                                                                    | `./output`   |
| `--out-title`    | `SM_OUT_TITLE`    | Website title (shown on the index page and on the browser tab title for each recipe)                                | `Recipes`    |
| `--out-base-url` | `SM_OUT_BASE_URL` | Base URL for sitemap/links; output not standards-compliant unless set to an absolute URL like `https://example.com` | `/`          |
| `--clean-slate`  | `SM_CLEAN_SLATE`  | Wipe output directory before building                                                                               | `false`      |
| `--no-clobber`   | `SM_NO_CLOBBER`   | Skip files that already exist                                                                                       | `false`      |
| `--no-png`       | `SM_NO_PNG`       | Skip generating `recipe.png`                                                                                        | `false`      |
| `--font-regular` | `SM_FONT_REGULAR` | TTF/OTF file to use instead of the bundled Liberation Sans Regular in `recipe.png` (`.ttc` collections unsupported) | *(bundled)*  |
| `--font-bold`    | `SM_FONT_BOLD`    | TTF/OTF file to use instead of the bundled Liberation Sans Bold in `recipe.png`                                     | *(bundled)*  |
| `-v`             |                   | Verbose logging                                                                                                     | `false`      |

CLI flags take precedence over environmental variables. `--clean-slate` and `--no-clobber` are mutually exclusive.

### Providing an API Token

The Mealie API token is resolved from the first available source:

1. `--mealie-token` flag (supports `file:///path/to/token`)
2. `SM_MEALIE_TOKEN` env var (supports `file:///path/to/token`)
3. `/run/credentials/static-mealie-token` file
4. `/run/secrets/static-mealie-token` file

The credential file paths match the default mount points for systemd/quadlet [credentials](https://systemd.io/CREDENTIALS/) (`LoadCredential=`/`$CREDENTIALS_DIRECTORY`) and Podman/K8s [secrets](https://docs.podman.io/en/latest/markdown/podman-secret-create.1.html).

## Demo Site

**[https://abyrne55.github.io/static-mealie/](https://abyrne55.github.io/static-mealie/)**

A live demo is deployed automatically via GitHub Pages on every push to `main`. It uses the mock Mealie server detailed below.

## Technical Details

### Mealie API Mocking Tool

The `cmd/mockmealie/` directory contains a standalone mock Mealie API server with embedded sample recipes and images. Useful for development and testing without a live Mealie instance:

```sh
go run ./cmd/mockmealie                # starts on :9925
go run . --mealie-url http://localhost:9925 --mealie-token mock --out-dir output -v
```

The mock server accepts any Bearer token and serves 6 sample recipes covering various features (ingredient sections, fractional quantities, inline markdown, notes, and missing images).

### Output Structure

```text
output/
  index.html
  sitemap.xml
  {recipe-slug}/
    index.html
    recipe.md
    recipe.json
    recipe.png      (unless --no-png)
    image.webp      (if recipe has an image)
```

### `recipe.json`

Each recipe also gets a `recipe.json` for consumers that want structured data without parsing HTML or Markdown, such as a TRMNL polling plugin. Ingredients and instructions are pre-grouped by section heading. Text fields (description, steps, notes) are passed through as Mealie's raw Markdown.

```json
{
  "name": "Test Pasta",
  "description": "A simple pasta dish",
  "servings": "4",
  "prep_time": "10 minutes",
  "cook_time": "15 minutes",
  "total_time": "25 minutes",
  "image": "https://example.com/test-pasta/image.webp",
  "url": "https://example.com/test-pasta/",
  "ingredient_groups": [
    { "heading": null, "items": ["1 pound pasta"] },
    { "heading": "For the sauce", "items": ["1/2 cup cream"] }
  ],
  "instruction_groups": [
    { "heading": null, "steps": ["Boil pasta in salted water."] }
  ],
  "notes": [{ "title": "Tip", "text": "Use **fresh** pasta." }]
}
```

`heading` is `null` for an ungrouped section, `image` is `null` if the recipe has no image, and `url`/`image` are absolute (built from `--out-base-url`).

### `recipe.png`

Each recipe also gets a 1872x1404, 4-bit greyscale `recipe.png` sized for a TRMNL X, rendered in pure Go (no cgo) with bundled [Liberation Sans](fonts/LICENSE).

- **Layout:** the title sits top-left. Ingredients fill the left column, and steps fill the middle column, then the right. Each instruction section gets a black bar.
- **Yield:** "yields 30 cookies" is right-aligned in the top-right corner (a bare number like `4` becomes "yields 4 servings"). It moves left of the QR code when there is one.
- **QR code:** if `--out-base-url` is an absolute URL (like `https://example.com`), a QR code linking to the recipe's page is drawn in the top-right corner. Otherwise the corner stays empty.
- **Text size:** the body text is the largest size (44px down to 20px) at which the ingredients and steps fit. If they still don't fit at 20px, the steps are truncated with an ellipsis and a warning is logged.
- **Notes:** these never shrink the body text. Whole notes are placed, in order, at the bottom of the right column and then the left column, wherever free space remains. A note that fits nowhere is skipped and a warning is logged.
- **Missing glyphs:** characters the font lacks (such as `⅓` in some fonts) fall back to plain text like `1/3`, or `?`.

To use another font, mount it into the container (readable by UID 65532):

```sh
podman run --rm -v ./MyFont-Regular.ttf:/fonts/regular.ttf:ro -v ./MyFont-Bold.ttf:/fonts/bold.ttf:ro \
  ghcr.io/abyrne55/static-mealie:main --font-regular /fonts/regular.ttf --font-bold /fonts/bold.ttf ...
```

An unreadable or unparseable font file is a startup error rather than a silent fallback. Only single-font TTF/OTF files are supported: `.ttc` collections must be unpacked first, and some system fonts (such as macOS's Helvetica Neue) use a legacy character map that needs rewriting, for example with `fontTools`.

### Container Volume Permissions

For security, `static-mealie` runs as a non-root user inside the container. This complicates file permissions a bit: files produced by `mealie-static` will be owned by UID/GID 65532, so you'll have to use `sudo` if you wanted to edit/delete those output files. The easiest workarounds are to either use Podman named volumes (as shown in the [Podman Quick Start](#via-podman-and-demomealieio)) or just mount a temp dir so you don't have to worry about cleaning it up yourself.

```sh
TMPDIR=$(mktemp -d)
podman run --rm \
  -v $TMPDIR:/output:U,Z \
  -e SM_MEALIE_URL=http://your-mealie-url \
  -e SM_MEALIE_TOKEN=your-mealie-api-token \
  ghcr.io/abyrne55/static-mealie:main
python3 -m http.server 8282 --directory $TMPDIR
```

Alternatively, you can tell podman to map the in-container UID/GID to your actual UID/GID using `--user-ns`.

```sh
mkdir ./output
podman run --rm \
  --userns=keep-id:uid=65532,gid=65532 \
  -v ./output:/output:Z \
  -e SM_MEALIE_URL=http://your-mealie-url \
  -e SM_MEALIE_TOKEN=your-mealie-api-token \
  ghcr.io/abyrne55/static-mealie:main
python3 -m http.server 8282 --directory ./output
```

### Running Tests

```sh
go test ./...
```
