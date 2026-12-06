# Pedeef

**Merge, split, and edit PDFs on your device.** A small native desktop app
written in Go with [MyGo](https://github.com/egoist/mygo), with no webview, no
frontend build, and no cloud service. The PDF engine uses only the Go standard
library.

![Pedeef merge window](docs/screenshot-merge.png)

- **Merge**: drop in PDFs, Word/OpenDocument documents, Excel workbooks,
  PowerPoint presentations, text files, or images; drag rows to reorder (or use
  the arrow buttons); and save one combined PDF. PNG, JPEG, and GIF images are
  embedded natively; LibreOffice-backed inputs are converted in batches.
- **Preview and drag-reorder**: before saving a merge, review the exact output
  page ranges, drag rows to change their order, then open the real merged PDF
  in your system viewer.
- **Split**: create one PDF per page, or save custom ranges such as
  `1-3, 5, 8-10`, into a single ZIP archive. WinRAR, Finder, and Explorer can
  open it.
- **Edit**: open a PDF, add editable text boxes, images, or signature images,
  drag them into place, and save a new PDF. Existing page content and layout are
  copied unchanged; edits are separate transparent layers.
- **Native UI**: MyGo draws the interface on the GPU from Go. It uses the
  system light or dark theme and needs no WebView.
- **Fast and quiet**: files are read and written off the UI thread, the list is
  virtualized, and encoded page streams are copied rather than rasterized or
  re-compressed. Progress is reported while work runs.
- **Local by design**: the app contains no network code. Sources are converted
  locally with the Go PDF writer or the LibreOffice installed on your computer;
  nothing is uploaded.

![Pedeef merge preview](docs/screenshot-preview.png)

![Pedeef edit window](docs/screenshot-edit.png)

![Pedeef split window](docs/screenshot-split.png)

## Requirements

- [Go](https://go.dev/dl/) 1.27.3 or later.
- Linux only: the GTK 3 runtime MyGo's native UI uses. No C toolchain or cgo is
  needed to build the app.
- **LibreOffice** to merge Office/OpenDocument, RTF, text, and the less common
  image formats: Word, Excel, PowerPoint, OpenDocument, RTF, text, BMP, TIFF,
  WebP, and SVG. PNG, JPEG, and GIF are converted natively. Merges of PDFs and
  those common images, and all splitting, work without LibreOffice. Pedeef looks for
  `soffice`/`libreoffice` in `PATH` and the standard macOS and Windows install
  locations. Set `PEDEEF_SOFFICE` to an executable path if it lives elsewhere.
- **A PDF page renderer for editing**: [Poppler](https://poppler.freedesktop.org/)'s
  `pdftoppm` when present, otherwise LibreOffice. Page images are rendered only
  for the editor preview; saved PDFs keep their original vector content.
  Editing needs one of these tools, and the same `PEDEEF_SOFFICE` override
  applies to the LibreOffice fallback.

Merge accepts:

| Family | Extensions |
|---|---|
| PDF | `.pdf` |
| Word / OpenDocument | `.doc`, `.docx`, `.odt`, `.rtf` |
| Excel / OpenDocument | `.xls`, `.xlsx`, `.ods` |
| PowerPoint / OpenDocument | `.ppt`, `.pptx`, `.odp` |
| Images | `.png`, `.jpg`, `.jpeg`, `.gif`, `.bmp`, `.tif`, `.tiff`, `.webp`, `.svg` |
| Text | `.txt` |

PNG, JPEG, and GIF images are embedded directly. Other image formats and office
documents use LibreOffice. Split accepts PDF files only.

The `mygo` CLI is pinned as a [Go tool](https://go.dev/doc/modules/managing-dependencies#tools)
in `go.mod`, so Bun, npm, and Node are not needed.

## Run

```sh
go tool mygo dev
```

The first run downloads the pinned MyGo CLI and its modules. Cmd+O on macOS,
Ctrl+O elsewhere, opens files without reaching for the mouse.

## Test

```sh
go test ./...
go tool mygo vet .        # MyGo's native UI lifetime checks
go vet ./...
```

The PDF engine tests use generated fixtures, including a PDF 1.5 file with a
compressed cross-reference stream and compressed object stream. Conversion
tests run when LibreOffice is installed. Page-rendering and visual edit tests
need `pdftoppm` or LibreOffice and are skipped otherwise. A benchmark merges
3 × 100-page documents:

```sh
go test . -run '^$' -bench 'BenchmarkMerge100Pages|BenchmarkSplitArchive|BenchmarkImageToPDF' -benchmem
```

On a 2019 13-inch-class x86 laptop, `BenchmarkMerge100Pages` currently runs
at about **2.2 ms, 763 KB, and 2,811 allocations for a 300-page merge** (3 × 100
pages, including reading and writing the files). Before the allocation work it
was about 2.7 ms, 1.1 MB, and 10,359 allocations, so this is roughly 18% faster,
31% less allocated, and 73% fewer heap objects with the same PDF engine and
layout-preserving output. Timings depend on the machine and the PDFs.
`BenchmarkSplitArchive` is about 0.49 ms, 83 KB, and 1,033 allocations for its
12-page archive fixture.

The hot paths are written to keep temporaries on the stack or in reusable
fixed buffers:

- PDF integers and real numbers are parsed directly from source bytes, without
  allocating token strings or calling `strconv`. Common integers and references
  are returned from small pre-boxed caches instead of escaping through a new
  interface value each time.
- Names are interned per document, and frequently used PDF names are shared
  across documents. Escaped names are still decoded into a 64-byte stack buffer.
- Shared inherited page-tree values (Resources, MediaBox, and CropBox) become
  synthetic indirect objects once per document, so the exporter copies them once
  rather than once per page. Page reference interfaces come from the boxed cache.
- Content streams whose dictionary only holds `/Length` do not allocate a copied
  dictionary; the length is written from the stream data.
- Output and ZIP writers reuse a pooled 64 KiB buffer. The xref offset table uses
  a 2,048-entry stack array for ordinary documents, falling back to the heap for
  very large outputs. Page job slices are sized before they are built.
- The writer formats numbers, names, hex strings, and xref entries into a
  fixed 512-byte scratch buffer. Dictionary keys sort in a 16-element stack
  array, and the output path avoids `fmt`/`strings.Builder` allocations.
- `io.StringWriter` is used for string writes, avoiding a `[]byte` conversion
  for every object header, delimiter, and keyword.
- Inline page-tree attributes are materialized in place, and shared inherited
  values are interned as indirect objects. Page dictionaries are copied once into
  the output rather than being cloned twice.
- Page slices, xref tables, object maps, reference maps, and visited maps are
  pre-sized when the document reports a reliable count.
- Source/output identity checks use `os.SameFile` instead of walking and
  canonicalizing every symlink component.
- UI row action keys use a comparable struct instead of formatting a new string
  each frame.

### Build errors and undefined identifiers

Build the **package**, not a single file. `go run main.go` or an editor set to
run only the open file compiles `main.go` alone, so identifiers declared in
[`app.go`](app.go), [`view.go`](view.go), or the platform renderer files appear
undefined. Use:

```sh
go run .
go tool mygo dev
```

or the shorthand:

```sh
make run
```

Run every correctness check, including builds for Linux, macOS, Windows, and
WASM, with:

```sh
make check
```

If a stale dependency is suspected:

```sh
go mod download
go clean -cache
```

## Build

```sh
go tool mygo build
```

Builds are written to `build/` with MyGo's native packaging for the current
platform (an app bundle and DMG on macOS, an installer on Windows, or an
executable plus `.deb`/`.rpm`/installer archive on Linux). The source also
builds as a single binary:

```sh
CGO_ENABLED=0 go build .
```

Build for macOS and Windows from Linux or another host:

```sh
go tool mygo build -platform darwin/universal,windows/amd64 \
  -skip-dmg -skip-installer
```

This produces an unsigned macOS `.app` bundle and a Windows `.exe`. Disk images,
code signing, notarization, and the NSIS Windows installer need their native
toolchains. Sign the macOS app with a Developer ID on a Mac before distributing
it; Windows binaries should be code-signed before release.

## How it works

### Native UI

The view is a function of app state, written with MyGo's `ui` package. The
window, dialogs, file drops, keyboard shortcuts, progress bar, and theme come
from MyGo.

File inspection and PDF operations run in goroutines. They publish state through
`Window.Update` when finished, and update throttled progress through a mutex-guarded
job snapshot followed by `Window.Invalidate`. The view never blocks on disk I/O
or PDF work. See the [MyGo native UI documentation](https://mygo.run/docs/ui)
and the [desktop APIs](https://mygo.run/docs/native).

### Merge preview

Clicking **Preview & merge** converts the non-PDF inputs once and reads every
resulting PDF. The preview screen then shows the exact output page range for
each source, in merge order, and the final page count. Drag any row (or use
the grip) to change the merge order; page ranges update immediately and the
prepared PDFs are reused. **Open PDF preview**
writes a temporary merged PDF and opens it in the desktop's PDF viewer so the
actual content can be checked before saving. **Merge & Save** asks for the
destination and merges the already-prepared PDFs without converting them a
second time. **Back** removes the prepared temporary files.

The native preview does not rasterize PDF pages itself; the page plan is native
and page content opens in the system viewer.

### Mixed-file conversion

PDFs are merged directly by the PDF engine. PNG, JPEG, and GIF images are
embedded natively with the Go PDF writer: a normal JPEG keeps its original
DCT stream, while other images are decoded, oriented from EXIF when needed, and
embedded with Flate compression. Each image becomes one centered, fitted A4
page. This avoids a LibreOffice launch per image.

All remaining LibreOffice-backed files are converted in batches. One headless
LibreOffice process converts every file in a batch, so startup is paid once for
a group instead of once per file. Files with the same base name go into separate
batches because LibreOffice derives the output name from it. If an output is
missing, only that file is retried individually so a single bad document cannot
discard the rest. Each batch gets its own timeout and progress stage.

`prepareMerge` keeps converted PDFs in a private temporary directory and removes
the whole directory after the merged PDF is written, so the preview and save
steps reuse the conversions without doing them again. LibreOffice is not
bundled: it is found at runtime in `PATH`, the standard application locations,
or `PEDEEF_SOFFICE`. The app never invokes a shell; paths are passed to
`exec.Command` as separate arguments.

### Non-destructive editing

The Edit tab opens a PDF and renders the current page with `pdftoppm` or
LibreOffice for display. Added text, images, and signatures are kept as editor
items in page-relative coordinates and can be dragged, resized, edited, or
removed. Page navigation works on multi-page files.

Saving never reflows or rewrites existing page content. Each edited page keeps
its original content streams and resources; a `q`/`Q` wrapper isolates the
original graphics state, and a separate overlay content stream is appended with
the new text or image XObjects. This preserves the existing layout, fonts,
vectors, images, annotations, page boxes, and rotation. Rotated and cropped
pages are mapped back into page coordinates.

Text overlays use the PDF standard Helvetica font with WinAnsi encoding. Images
and signatures can be PNG, JPEG, or GIF; transparent PNGs keep their alpha
channel. Characters the standard font cannot encode are rejected at save time.

### Image and batch conversion benchmarks

`BenchmarkImageToPDF` embeds a 300 × 200 PNG in roughly **2 ms** with about
**1.1 MB allocated** and 82 allocations, with no external process. A three-file
text conversion has been clocked at about **3.6 s** for one batched LibreOffice
launch, compared with roughly **7 s** for three separate launches on the same
machine. Conversion time still depends on document complexity and LibreOffice.

### Standard-library PDF engine

The PDF engine's files in this directory (`pdf_parser.go`, `pdf_document.go`,
`pdf_decode.go`, `pdf_build.go`, `pdf_merge.go`, and their supporting types)
form a focused PDF reader and writer, not a rasterizer:

- Reads classic cross-reference tables and cross-reference streams, including
  incremental-update `/Prev` chains, hybrid `/XRefStm` tables, compressed object
  streams, and inherited page attributes.
- Decodes structural streams with Flate (zlib/raw deflate), LZW, ASCIIHex,
  ASCII85, and RunLength filters, including PNG and TIFF predictors.
- Copies page content, fonts, images, and other resources as their original
  encoded streams; object references are remapped into a new file instead of
  flattening pages.
- Writes a new PDF 1.7 document with a flat page tree, fresh cross-reference
  table, and an Info dictionary. Output is written to a temporary file in the
  destination folder and renamed into place only after it is complete.
- Rejects encrypted PDFs rather than producing a broken or insecure result.
- Splits return one ZIP archive with human-readable entry names and
  zero-padded page numbers. The archive is written atomically, and a duplicate
  range gets a suffix such as ` (2)` instead of replacing an entry.

The PDF specification used is [ISO 32000-1:2008 (PDF 1.7)](https://opensource.adobe.com/dc-acrobat-sdk-docs/pdfstandards/PDF32000_2008.pdf).

### Memory on Linux

The largest part of Pedeef's idle memory on Linux is not the Go heap: it is
the Mesa OpenGL stack that MyGo probes before it can decide whether a GPU is
usable. In a software-rendered environment, `libLLVM` alone was about 50 MB
RSS, even though MyGo then drew on its CPU renderer.

Before the first window is created, Pedeef checks for an accessible GPU device
(`/dev/nvidia*`, `/dev/dri/renderD*`, or WSL's `/dev/dxg`). If there is none,
it sets `MYGO_GPU=0` and goes straight to MyGo's CPU renderer. This avoids
loading Mesa's LLVM rasterizer at all:

| Linux idle, 1920×921 window | RSS |
|---|---:|
| OpenGL probe, software Mesa | ~119 MB |
| CPU renderer (no accessible GPU) | **~52 MB** |

The Go live heap is only a few megabytes; the rest is the stripped executable,
GTK, fonts, and anonymous buffers. On a machine with a GPU device, the
accelerated OpenGL path is kept, and `MYGO_GPU=1` or `MYGO_GPU=0` can force
either renderer. The CPU renderer redraws only damaged regions and is
comfortable for this utility's UI.

### Deliberate limits

Pedeef handles the page-level content of everyday PDFs. It does not rebuild every
document-level feature when pages are copied into a new file:

- **Office and uncommon-image conversion depends on LibreOffice.** Its
  fidelity, fonts, and page layout are whatever LibreOffice produces. Native
  PNG, JPEG, and GIF images use the Go writer. The app does not embed Microsoft
  Office engines.
- **Editing is non-destructive overlay editing.** Existing PDF text is not
  rewritten or reflowed. New text is an independently editable overlay, so the
  original page layout cannot move. Text overlays use Helvetica/WinAnsi rather
  than the document's font.
- **The editor needs a page image renderer.** Poppler or LibreOffice must be
  available to display pages while editing. The saved PDF itself is still
  written by the standard-library PDF engine.
- **Password-protected PDFs** are not supported. Remove the password with the
  app that owns it first.
- **Split archives are ZIP, not RAR.** RAR is proprietary and the Go standard
  library cannot create it. The app writes ZIP, which WinRAR opens normally; it
  does not fake a `.rar` file.
- **AcroForm fields, bookmarks/outlines, tagged-PDF structure, document
  attachments, and catalog-level named destinations** are not recreated.
  Page annotations and links to pages included in the same output are copied.
  A split can leave a link to a page outside the new file inert.
- Output is not optimized for size or linearized for fast web loading.
- Unknown filters on structural streams (xref/object streams) mean the file
  cannot be opened. Page content filters are copied as-is.

For these cases, a full PDF toolkit is a better fit. Pedeef is intentionally a
small, dependable PDF utility.

## Project layout

All Go code lives in this directory as one `main` package. There are no
internal packages or nested source directories.

```
main.go                 window and app startup
Makefile                run/test/check/build shortcuts
app.go                  state, async jobs, dialogs, actions
view.go                 native UI
convert.go              mixed-file detection and LibreOffice conversion
edit.go                 editor state, file actions, image loading, saving
edit_view.go            native page editor, overlay dragging and properties
edit_render.go          Poppler/LibreOffice page rendering for the editor
pdf_edit.go             page geometry and vector-preserving overlay PDF writer
process_other.go        window helper for non-Windows platforms
process_windows.go      hides LibreOffice's console window on Windows
ranges.go               page-range parser and formatting
icons.go                inline SVG icons
renderer_linux.go       automatic CPU-renderer fallback without a GPU
renderer_other.go       keeps the native GPU backend on macOS and Windows

pdf_errors.go           PDF errors
pdf_types.go            PDF values, dictionaries, references
pdf_parser.go           tokens, objects, streams
pdf_document.go         cross-reference chains, object streams, page tree
pdf_decode.go           stream filters and predictors
pdf_build.go            page copying, reference remapping, PDF writer
pdf_merge.go            merge/split operations, ZIP archives, file naming
pdf_parser_test.go      parser tests
pdf_decode_test.go      decoder tests
pdf_test.go             engine and archive tests, benchmarks
convert_test.go         file-kind, conversion, preview, and mixed-merge tests
pdf_edit_test.go        overlay writer, rotation, rendering, and edit tests

docs/                   screenshots
resources/              app icon required by MyGo
```

## Credits

Made with ❤️ by [haloapping](https://haloapping.onrender.com) + Anak Intern.

## License

MIT. See [LICENSE](LICENSE).
