# Image Server

**Upload once. Get the right image for every screen.**

Image Server is a self-hosted image processing service written in Go, powered by libvips. Turn one original into product thumbnails, square avatars, wide cards, and WebP images by changing the filename in a URL. Variants are generated on demand and saved for reuse.

Run it locally with files on disk, or connect Amazon S3 and serve your images through a CDN. Your application stores the image hash; Image Server handles resizing, cropping, and format conversion.

[Quick start](#quick-start) · [Resize examples](#resize-examples) · [HTTP API](#server) · [Signed URLs](#signed-urls-authentication) · [Configuration](#server-configuration)

## One image, many possibilities

![Original sample: an orange camper van beside a turquoise alpine lake](docs/images/sample.jpg)

The same original, processed by Image Server:

| Keep the whole scene | Make a square thumbnail | Fill a wide card |
| :---: | :---: | :---: |
| ![Proportional resize of the full scene](docs/images/w480.jpg) | ![Square center crop of the camper van](docs/images/x240.jpg) | ![Wide center crop of the lake and van](docs/images/480x240.jpg) |
| `w480.jpg` · 480 × 320 | `x240.jpg` · 240 × 240 | `480x240.jpg` · 480 × 240 |

The original is an AI-generated sample included in this repository. Every variant above is actual server output. [Sample source and regeneration instructions](docs/images/README.md).

## Why use it?

- **Keep image work out of your app.** Request the dimensions you need from a URL, without writing a separate upload and resize pipeline.
- **Serve different layouts from one original.** Use proportional resizing, centered crops, or explicit crop regions for avatars, catalogs, and responsive pages.
- **Choose format and quality per request.** Export JPEG, WebP, PNG, and GIF; read HEIC/HEIF inputs when supported by your libvips installation.
- **Prepare variants ahead of time.** Generate several sizes during upload or batch-process an existing image.
- **Choose local or cloud storage.** Start without cloud credentials, then use S3 and your CDN when needed.
- **Control access and observe the service.** HMAC-signed URLs, Prometheus metrics, Statsd, health checks, and signed webhooks are built in.

## Quick Start

Run these commands from the repository root.

### Start the server

**Docker**

Prebuilt images are published on Docker Hub as [`richardiux/image-server`](https://hub.docker.com/r/richardiux/image-server) for `linux/amd64` and `linux/arm64`. Each release is tagged with its version (for example `1.28.0`), and `latest` points at the newest one. Pin a version in production.

```bash
docker run --rm --name image-server \
  -p 127.0.0.1:7000:7000 -p 127.0.0.1:7002:7002 \
  -e UPLOADER=noop \
  -e ALLOWED_EXTENSIONS=jpg,gif,webp,png \
  -v image-server-data:/opt/image-server/public \
  richardiux/image-server:1.28.0
```

To build the image yourself instead, run `docker build -t image-server .` and use `image-server` as the image name.

This uses local storage, persists images in a Docker volume, and needs no AWS credentials. The image API is at `http://localhost:7000`; health checks and metrics are on port `7002`.

**Or build from source**

Use the Go version declared in [`go.mod`](go.mod) (currently Go 1.27.4) and install libvips with its development headers:

```bash
# macOS
brew install vips

# Ubuntu/Debian
sudo apt-get install build-essential pkg-config libvips-dev

# Build and run with local storage
go build -o image-server .
./image-server server --uploader noop --extensions jpg,gif,webp,png
```

### Upload the included sample

In another terminal, upload the original. This example uses Python 3 to read the returned hash:

```bash
response=$(curl --fail --silent --show-error \
  -H 'Content-Type: image/jpeg' \
  --data-binary @docs/images/sample.jpg \
  http://localhost:7000/demo)
printf '%s\n' "$response"

hash=$(printf '%s' "$response" | python3 -c 'import json, sys; print(json.load(sys.stdin)["hash"])')
image_path=$(printf '%s' "$hash" | sed 's|^\(...\)\(...\)\(...\)|\1/\2/\3/|')
base="http://localhost:7000/demo/$image_path"
```

The response contains `hash`, `width`, `height`, and `content_type`. The hash identifies the original; the URL splits its first nine characters into three directory segments.

### Request your first variants

Continue in the same terminal:

```bash
# Resize to 480 pixels wide, keeping the original aspect ratio
curl --fail "$base/w480.jpg" -o landscape.jpg

# Generate a square thumbnail, cropped from the center
curl --fail "$base/x240.jpg" -o thumbnail.jpg

# Fill a 480 × 240 card without stretching the image
curl --fail "$base/480x240.jpg" -o card.jpg

# Convert to WebP and choose compression quality
curl --fail "$base/w480-q80.webp" -o landscape.webp
```

Open the downloaded files to see the results. Each new filename creates a variant on its first request; later requests reuse the saved file.

## Resize examples

Append a filename to the image's base URL (`$base` in the walkthrough):

| Filename | Result | Useful for |
| --- | --- | --- |
| `w480.jpg` | 480 px wide, preserving aspect ratio | Article images and responsive layouts |
| `x240.jpg` | 240 × 240, center-cropped | Avatars and product thumbnails |
| `480x240.jpg` | 480 × 240, resized to cover and center-cropped | Cards and banners |
| `w480-q50.jpg` | Proportional resize with JPEG quality 50 | Choosing a size/quality tradeoff |
| `w480-q80.webp` | Proportional resize encoded as WebP | WebP versions for the web |
| `full_size.png` | Original dimensions, re-encoded as PNG | Format conversion without resizing |
| `c0.250_0.250_0.750_0.750-w480.jpg` | Crop the middle half, then shrink to at most 480 px wide | Selecting a specific region |

Two dimensions mean **fill and crop**, so the image keeps its proportions. Explicit crop regions use normalized coordinates; see [Cropping](#cropping) for the full syntax. PNG requests require `--extensions jpg,gif,webp,png`; JPEG, GIF, and WebP are enabled by default.

### Pick a region

`c0.250_0.250_0.750_0.750-w480.jpg` selects the middle 50% of the original in both directions, then reduces its width to 480 pixels. Unlike a centered crop to fixed dimensions, this lets you choose exactly which part of the original to keep.

![Explicit region crop, showing the camper van and lake in more detail](docs/images/c0.250_0.250_0.750_0.750-w480.jpg)

```bash
curl --fail "$base/c0.250_0.250_0.750_0.750-w480.jpg" -o detail.jpg
```

### Use it in a page

Replace the example host and image path with your own. Width variants make a natural `srcset`:

```html
<img
  src="https://images.example.com/demo/abc/def/012/3456789abcdef0123456789ab/w480.jpg"
  srcset="
    https://images.example.com/demo/abc/def/012/3456789abcdef0123456789ab/w480.jpg 480w,
    https://images.example.com/demo/abc/def/012/3456789abcdef0123456789ab/w960.jpg 960w
  "
  sizes="(max-width: 600px) 100vw, 480px"
  alt="Orange camper van beside an alpine lake"
  loading="lazy"
/>
```

## Server

### Uploading Images

Images are uploaded to a namespace. Namespaces group image types (e.g., avatars vs product images may need different sizes).

**Upload from URL:**
```bash
curl -X POST "http://localhost:7000/products?source=https://example.com/image.jpg"
```

**Upload binary data:**
```bash
curl --data-binary "@./image.jpg" -X POST http://localhost:7000/products
```

**Response:**
```json
{
  "hash": "6e0072682e66287b662827da75b244a3",
  "height": 600,
  "width": 800,
  "content_type": "image/jpeg"
}
```

**Upload and process immediately:**
```bash
curl --data-binary "@./image.jpg" -X POST "http://localhost:7000/products?outputs=x300.jpg,x300.webp"
```

### Retrieving Images

Images are accessed via their hash, partitioned into path segments:

```
GET http://localhost:7000/{namespace}/{hash[0:3]}/{hash[3:6]}/{hash[6:9]}/{hash[9:]}/{dimensions}.{format}
```

**Examples:**

```bash
# By width (maintains aspect ratio)
GET http://localhost:7000/products/6e0/072/682/e66287b662827da75b244a3/w200.jpg

# Square crop
GET http://localhost:7000/products/6e0/072/682/e66287b662827da75b244a3/x200.jpg

# Specific dimensions (width x height)
GET http://localhost:7000/products/6e0/072/682/e66287b662827da75b244a3/300x200.jpg

# With quality adjustment (1-100)
GET http://localhost:7000/products/6e0/072/682/e66287b662827da75b244a3/x200-q50.jpg

# WebP format
GET http://localhost:7000/products/6e0/072/682/e66287b662827da75b244a3/x200.webp

# Crop a region, then limit the width to 1024
GET http://localhost:7000/products/6e0/072/682/e66287b662827da75b244a3/c0.050_0.640_0.390_0.920-w1024-q90.jpg
```

### Cropping

`c<x0>_<y0>_<x1>_<y1>[-w<width>][-q<quality>].<format>` cuts a rectangle out of the original before resizing.

- The coordinates are the left, top, right and bottom edges as fractions of the image, measured on the upright image (EXIF orientation applied first, as in every other variant).
- Each coordinate is written with exactly three decimals: `0.000` to `1.000`. This gives each region one file name, so it is processed and cached once.
- Pixel edges are `floor(coordinate × size)`, so `1.000` reaches the edge of the image.
- `-w` is a maximum width (1–99999): the crop is scaled down to fit and never enlarged. Without `-w` the crop keeps its size. `-q` is 1–100. Neither takes leading zeros.
- Invalid boxes (wrong precision, outside 0–1, `x0 >= x1` or `y0 >= y1`, or smaller than one pixel on the original) return `400`, also when listed in `outputs` for uploads and `/process`.

Every distinct region creates a new file, locally and in remote storage. If URLs can be built by untrusted clients, enable [signed URLs](#signed-urls-authentication) with `--require-signature-for-reads`.

### Image Information

```bash
curl http://localhost:7000/products/6e0/072/682/e66287b662827da75b244a3/info.json
```

### Batch Processing

Process multiple sizes for an existing image:

```bash
curl -X POST "http://localhost:7000/products/6e0/072/682/e66287b662827da75b244a3/process?outputs=x100.jpg,x200.jpg,x300.webp"
```

## Signed URLs (Authentication)

Secure your image server by requiring signed URLs for uploads (and optionally reads). This works similarly to AWS S3 pre-signed URLs.

### Setup

1. **Generate a signing secret:**
   ```bash
   ./image-server generate-secret > /etc/image-server/secrets.txt
   ```

2. **Start the server with signature validation:**
   ```bash
   ./image-server server \
     --require-signature \
     --signing-secrets-file /etc/image-server/secrets.txt \
     --signature-max-ttl 60
   ```

3. **Generate signed URLs in your backend application:**

   The signature algorithm:
   ```
   StringToSign = METHOD + "\n" + PATH + "\n" + EXPIRES_UNIX_TIMESTAMP
   Signature = Base64RawURL(HMAC-SHA256(secret, StringToSign))
   ```

   URL format:
   ```
   POST /namespace?X-Expires=1702156800&X-Path=/namespace&X-Signature=...
   ```

   Go example:
   ```go
   import "github.com/image-server/image-server/core/signature"

   signer := signature.NewSigner("your-secret", "https://images.example.com")
   url := signer.SignURL("POST", "/products", 15*time.Minute)
   ```

4. **Test with the CLI:**
   ```bash
   ./image-server sign-url \
     --secret "your-secret" \
     --base-url "https://images.example.com" \
     --method POST \
     --path /products \
     --ttl 15m
   ```

### Configuration Options

| Flag | Description | Default |
|------|-------------|---------|
| `--require-signature` | Enable signature validation for uploads | `false` |
| `--require-signature-for-reads` | Also require signatures for GET requests | `false` |
| `--signing-secrets-file` | Path to file with secrets (one per line) | - |
| `--signature-max-ttl` | Maximum allowed TTL in minutes | `60` |

### Secret Rotation

The secrets file supports multiple secrets for rotation. Add new secrets to the top of the file:

```
new-secret-abc123
old-secret-xyz789
```

The server validates against all secrets, so you can:
1. Add the new secret
2. Update your backend apps to use it
3. Remove the old secret after existing URLs expire

### Path-Based Signing

Sign a path prefix to allow uploads to any path under it:

```bash
# Sign for entire namespace
./image-server sign-url --secret "..." --path /products --ttl 15m
# Allows: POST /products, POST /products/abc/def/...

# Sign for specific path only
./image-server sign-url --secret "..." --path /products/abc/def/ghi/jkl --ttl 15m
# Allows only that exact path
```

## Renaming and Deleting Namespaces

Whole namespaces can be renamed or deleted, and single images deleted, in local storage and, with the S3 uploader, in the bucket. All are off by default.

```bash
./image-server generate-secret > /etc/image-server/admin-secrets.txt

./image-server server \
  --uploader noop \
  --allow-namespace-admin \
  --admin-signing-secrets-file /etc/image-server/admin-secrets.txt \
  --delete-namespace-pattern 'archive_[a-z0-9]+' \
  --allow-image-delete
```

The server refuses to start with `--allow-namespace-admin` but no admin secrets.

**Signing.** Requests use the [signed URL](#signed-urls-authentication) algorithm, but only the admin secrets are accepted (upload secrets are not), a signature is always required, and the signed path must equal the request path (no prefix signing). Signing `DELETE /products` does not allow `POST /products/rename/x`, or the other way round, or the delete of an image in it.

**Rename** moves a namespace to a new name:

```
POST /{namespace}/rename/{to}
200 {"from": "products", "to": "archived_products", "status": "renamed"}
```

- `200` with `"status": "missing"` when `{namespace}` does not exist, so a retry after a rename that succeeded is safe (with S3, such a retry returns `renamed`; see below)
- `409` with `"status": "conflict"` when `{to}` already exists; the target is never overwritten
- `400` when `{to}` is not a valid namespace name, is the same as `{namespace}`, or is reserved (`tmp`)

With local storage the rename is a single atomic directory rename. S3 has no rename, so the server copies every object to the new name, then deletes the old ones; this takes longer for large namespaces. A `{to}/.rename.json` marker names the source, the state (`running`, then `done`) and, once done, the number of objects moved:

- If the rename stops part way (an error or a restart), retrying the same rename finishes it and returns `renamed`, without copying again what was already copied. The partial target is not taken for an existing namespace.
- Retrying the same rename after it completed returns `renamed`, as long as the source is still empty and the target holds at least the objects it recorded. If objects have gone from the target since, it returns `409`.
- Any other rename ignores the marker: a target with content is `409`, and nothing anywhere is `missing`. Renaming the target again (e.g. back to its old name) moves the marker away with the rest of its objects, and deleting the namespace removes it.

Requests to either namespace wait until the rename is done.

In S3, rename copies `--rename_copy_workers` objects at once (default 16), and rename and delete send `--delete_workers` delete requests of up to 1,000 keys at once (default 8). Lower them to reduce the load on the store, at the cost of slower renames and deletes.

**Delete** removes a namespace with every image in it, permanently. Only namespaces whose whole name matches `--delete-namespace-pattern` can be deleted; without a pattern, delete returns `404`.

```
DELETE /{namespace}
200 {"namespace": "archive_2024", "status": "deleted", "images_deleted": 312, "files_deleted": 4120}
```

- `200` with `"status": "missing"` and zero counts when the namespace does not exist
- With S3, objects are deleted in batches of 1,000, then the local copies; a retry after a failure deletes what is left
- `403` when the name does not match the pattern

**Delete image** removes one image, permanently: its original, `info.json` and every variant, locally and, with the S3 uploader, every object under `{remote_base_path}/{namespace}/{h0-3}/{h3-6}/{h6-9}/{h9-32}/`. It needs `--allow-image-delete` as well as `--allow-namespace-admin`; without it, the route returns `404`. `--delete-namespace-pattern` does not apply: images are deleted from live namespaces.

```
DELETE /{namespace}/{h0-3}/{h3-6}/{h6-9}/{h9-32}
200 {"namespace": "products", "hash": "6e0072682e66287b662827da75b244a3", "status": "deleted", "files_deleted": 4}
```

- `200` with `"status": "missing"` and `"files_deleted": 0` when the image does not exist, so retries are safe
- `files_deleted` counts objects in the bucket with the S3 uploader (local files are a copy of them), else local files
- With S3, the objects are deleted first, then the local copies; on an error (`500`) the local copy stays and a retry deletes what is left
- `400` for a reserved namespace name (`tmp`)
- A trailing slash is accepted; sign the path exactly as it is sent

Afterwards the original and every variant return `404`, also when they would be read back from the bucket or generated again. The server's own caches (files on disk and decoded originals in memory) are cleared. A CDN or browser that cached a response (e.g. with `--cache_control ... immutable`) can still serve it: purge it there.

A renamed namespace is still served under its new name.

Requests that are generating variants or uploading into a namespace, including variant uploads that continue after the response, finish before it is renamed or deleted, or an image in it is deleted, so nothing recreates what was removed. Image deletes take the same lock, so they wait for (and hold up) requests, renames and deletes in that namespace. A rename or delete waits at most 10 seconds (or until the caller disconnects) for the requests in the namespace; new requests are not held up while it waits. If the namespace is still busy it returns `503` with `Retry-After: 30` and changes nothing; retry later. This coordination is within one server process: run one server per storage location while renaming or deleting. These routes log one line per request, including the caller's `X-Request-Id`, and count requests in `image_server_namespace_admin_total{op, result}` (`op` is `rename`, `delete` or `delete_image`; `result` is `busy` for a `503`).

| Flag | Description | Default |
|------|-------------|---------|
| `--allow-namespace-admin` | Enable renaming and deleting namespaces | `false` |
| `--admin-signing-secrets-file` | Secrets for admin requests (one per line) | - |
| `--delete-namespace-pattern` | Regex the whole name must match to delete | - (delete disabled) |
| `--allow-image-delete` | Enable deleting single images (needs `--allow-namespace-admin`) | `false` |

Admin signatures use `--signature-max-ttl`. In the Docker image, pass these flags in `CUSTOM_FLAGS`, e.g. `CUSTOM_FLAGS="--allow-namespace-admin --admin-signing-secrets-file /run/secrets/admin --allow-image-delete"`.

## Webhooks

Send HTTP notifications to external systems when images are uploaded or processed. Useful for triggering downstream workflows like OCR, ML pipelines, or cache invalidation.

### Setup

```bash
./image-server server \
  --webhook-url "https://api.example.com/webhooks/images" \
  --webhook-secret "$(./image-server generate-secret)" \
  --webhook-timeout 10 \
  --webhook-events "uploaded,batch_complete"
```

### Events

| Event | Trigger | Use Case |
|-------|---------|----------|
| `uploaded` | Original image uploaded to storage | Start processing pipeline |
| `processed` | Each image variant processed | Cache warming |
| `failed` | Processing error | Alerting |
| `batch_complete` | All variants done (or already existed) | Trigger downstream workflow |

By default, all events are sent. Use `--webhook-events` to filter.

### Payload Format

```json
{
  "event": "image.uploaded",
  "timestamp": "2025-12-09T15:30:00Z",
  "data": {
    "namespace": "products",
    "hash": "6e0072682e66287b662827da75b244a3",
    "width": 1920,
    "height": 1080,
    "content_type": "image/jpeg",
    "remote_url": "https://cdn.example.com/products/6e0/072/.../original"
  }
}
```

For `image.processed`:
```json
{
  "event": "image.processed",
  "timestamp": "2025-12-09T15:30:01Z",
  "data": {
    "namespace": "products",
    "hash": "6e0072682e66287b662827da75b244a3",
    "filename": "x300.webp",
    "format": "webp",
    "width": 300,
    "height": 300,
    "quality": 85,
    "remote_url": "https://cdn.example.com/products/6e0/072/.../x300.webp"
  }
}
```

### Security

Webhooks are signed with HMAC-SHA256. Verify the signature in your handler:

**Headers:**
```
X-Webhook-Signature: sha256=<hex-encoded-hmac>
X-Webhook-Timestamp: 1702135800
```

**Verification (Python):**
```python
import hmac
import hashlib

def verify_webhook(secret: str, timestamp: str, body: bytes, signature: str) -> bool:
    expected = "sha256=" + hmac.new(
        secret.encode(),
        f"{timestamp}.{body.decode()}".encode(),
        hashlib.sha256
    ).hexdigest()
    return hmac.compare_digest(expected, signature)

# In your handler:
if not verify_webhook(SECRET, request.headers["X-Webhook-Timestamp"],
                      request.body, request.headers["X-Webhook-Signature"]):
    return 401
```

**Verification (Go):**
```go
func verifyWebhook(secret, timestamp string, body []byte, signature string) bool {
    h := hmac.New(sha256.New, []byte(secret))
    h.Write([]byte(fmt.Sprintf("%s.%s", timestamp, string(body))))
    expected := "sha256=" + hex.EncodeToString(h.Sum(nil))
    return hmac.Equal([]byte(expected), []byte(signature))
}
```

### Configuration

| Flag | Description | Default |
|------|-------------|---------|
| `--webhook-url` | Endpoint URL (enables webhooks) | - |
| `--webhook-secret` | HMAC signing secret | - |
| `--webhook-timeout` | HTTP timeout in seconds | `10` |
| `--webhook-events` | Events to send (comma-separated) | all |

### Reliability

- Webhooks are sent asynchronously (non-blocking)
- Failed deliveries retry up to 3 times with exponential backoff (1s, 4s)
- Webhook failures don't affect image processing

## Cloud Storage (S3)

```bash
./image-server server \
  --uploader s3 \
  --aws_access_key_id $AWS_ACCESS_KEY_ID \
  --aws_secret_key $AWS_SECRET_KEY \
  --aws_bucket $AWS_BUCKET \
  --aws_region us-west-1 \
  --remote_base_path "images/" \
  --remote_base_url "https://cdn.example.com"
```

Files are stored under `{remote_base_path}/{namespace}/{h0-3}/{h3-6}/{h6-9}/{h9-32}/`, the same layout as the local directory: `original`, `info.json` and every variant. Uploads, including their `outputs`, are in the bucket before the request returns; variants generated by a read are uploaded in the background. Local files are a cache: they are deleted after `--max_file_age` minutes and read back from the bucket when needed.

By default, files missing locally are downloaded over HTTP from `--remote_base_url`, which must then be publicly readable, and uploads are marked `public-read`.

### Private buckets and S3-compatible stores

```bash
AWS_ENDPOINT_URL_S3=http://s3.internal:9000 \
AWS_ACCESS_KEY_ID=... AWS_SECRET_ACCESS_KEY=... AWS_REGION=us-east-1 \
./image-server server \
  --uploader s3 \
  --aws_bucket images \
  --aws_use_path_style \
  --aws_skip_acl \
  --s3_reads
```

| Flag | Description | Default |
|------|-------------|---------|
| `--s3_reads` | Read files missing locally from the bucket with the S3 credentials (`GetObject`), instead of over HTTP from `--remote_base_url`. The bucket can stay private. | `false` |
| `--aws_use_path_style` | Address the bucket in the URL path (`endpoint/bucket/key`), as most S3-compatible stores expect | `false` |
| `--aws_skip_acl` | Upload without the `public-read` ACL, for private buckets and stores that reject ACLs | `false` |

The endpoint, credentials and region come from the standard AWS SDK environment variables (`AWS_ENDPOINT_URL_S3` or `AWS_ENDPOINT_URL`, `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_REGION`) or the shared AWS config files. If the store rejects the SDK's default checksums, set `AWS_REQUEST_CHECKSUM_CALCULATION=when_required` and `AWS_RESPONSE_CHECKSUM_VALIDATION=when_required`.

With `--s3_reads`, `--remote_base_url` is only used for the `remote_url` in webhook payloads.

### Cache headers

For a CDN in front of the server, successful image reads (`original`, `info.json` and variants, `200`, `206` or `304`) can carry cache headers. Errors and other routes never do.

| Flag | Description | Default |
|------|-------------|---------|
| `--cache_control` | `Cache-Control` value, e.g. `public, max-age=31536000, immutable` | - (none) |
| `--cache_tag_header` | Header that carries the namespace, e.g. `Cache-Tag`, so a CDN can purge a namespace by tag | - (none) |

In the Docker image, set them with the `CACHE_CONTROL` and `CACHE_TAG_HEADER` environment variables.

File names are derived from their content and parameters, so a URL always serves the same bytes. With `--require-signature-for-reads`, a public cache serves cached files without checking signatures.

## Server Configuration

| Flag | Description | Default |
|------|-------------|---------|
| `--port` | Server port | `7000` |
| `--listen` | Listen address | `127.0.0.1` |
| `--local_base_path` | Local image storage directory | `public` |
| `--extensions` | Allowed file extensions | `jpg,gif,webp` |
| `--maximum_width` | Maximum output width | `1000` |
| `--default_quality` | Default JPEG/WebP quality | `85` |
| `--outputs` | Default output formats | - |
| `--uploader` | Storage backend (`s3` or `noop`) | auto |
| `--uploader_concurrency` | Parallel upload workers | `10` |
| `--processor_concurrency` | Parallel processing workers | `4` |
| `--http_timeout` | HTTP request timeout (seconds) | `5` |
| `--max_file_age` | Local file cleanup age (minutes) | `30` |

The default quality was 75 before 1.28.0. Variants already generated are reused as they are, so only new ones get the new default. To keep the old default, pass `--default_quality 75`, or set `CUSTOM_FLAGS="--default_quality 75"` in the Docker image.

## Admin Server

A separate admin server runs on port 7002 with health and metrics endpoints:

| Endpoint | Description |
|----------|-------------|
| `/probe/ready` | Readiness check |
| `/probe/live` | Liveness check |
| `/metrics` | Prometheus metrics |

## CLI Commands

### Process images locally

```bash
./image-server cli /path/to/images --outputs "x300.jpg,x300.webp"
```

### Copy local images to S3

`migrate` copies a local image tree to the bucket, with the same keys and content types the server uses, so a server using local storage can move to S3:

```bash
AWS_ENDPOINT_URL_S3=... AWS_ACCESS_KEY_ID=... AWS_SECRET_ACCESS_KEY=... AWS_REGION=... \
./image-server migrate \
  --local_base_path public \
  --aws_bucket images \
  --aws_use_path_style --aws_skip_acl \
  --dry_run
```

- Copies `original` (with the content type from `info.json`) and `info.json`. With `--variants`, rendered variants too; otherwise they are generated again when requested.
- Files already in the bucket are skipped, so it can be run again, e.g. after a failure or once more just before switching.
- `tmp/` and anything outside the `{namespace}/{h0-3}/{h3-6}/{h6-9}/{h9-32}/` layout is ignored.
- `--dry_run` lists what would be uploaded. `--namespace` limits the copy to one namespace, `--remote_base_path` sets the base path in the bucket, `--workers` (default 8) how many images are copied at once.
- It prints one line per file and a summary, and exits with an error if any upload failed.

### Generate signing secret

```bash
./image-server generate-secret
./image-server generate-secret --length 64 --count 3
```

### Generate signed URL

```bash
./image-server sign-url --secret "..." --path /namespace --ttl 15m
```

### Version

```bash
./image-server version
```

## Monitoring

### Prometheus Metrics

Available at `http://localhost:7002/metrics`

### Statsd

```bash
./image-server server --enable_statsd --statsd_host 127.0.0.1 --statsd_port 8125
```

Events:
- `image_server.image_request` - Image processed and uploaded
- `image_server.image_request.{format}` - By format (jpg, webp, etc.)
- `image_server.image_request_fail` - Processing failed
- `image_server.original_downloaded` - Original fetched from source
- `image_server.original_unavailable` - Original not found (404)

### Profiling

```bash
./image-server server --profile
# pprof available at http://localhost:6060
```

## Development

### Running locally

```bash
# Without S3
make dev-server

# With S3
export AWS_ACCESS_KEY_ID=...
export AWS_SECRET_KEY=...
export AWS_BUCKET=...
export AWS_REGION=...
export IMG_REMOTE_BASE_PATH=...
export IMG_REMOTE_BASE_URL=...
make dev-server-s3
```

### Tests

```bash
make test
# or
go test ./...
```

`make test-s3` runs the suite, including the S3 integration tests, against a throwaway S3-compatible store in Docker. Add `CHECKSUMS=when_required` to test with the SDK's default checksums turned off.

### Building

```bash
make build
# Creates binaries in bin/ for multiple platforms
```

## Error Handling

| Status | Description |
|--------|-------------|
| 401 | Invalid or missing signature (when signatures required) |
| 404 | Image not found |
| 400 | Invalid request parameters |

## License

MIT
