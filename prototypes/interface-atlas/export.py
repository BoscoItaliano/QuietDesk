"""Export each review entry as an HTML file with its own images, scripts and styles."""
import base64
import json
import mimetypes
import re
from pathlib import Path
from zipfile import ZIP_DEFLATED, ZipFile

SOURCE = Path(__file__).resolve().parent
OUTPUT = SOURCE.parents[1] / "outputs" / "quietdesk-interface-atlas"
styles = re.compile(r'<link\b[^>]*\brel="stylesheet"[^>]*\bhref="([^"]+)"[^>]*>', re.I)
scripts = re.compile(r'<script\b[^>]*\bsrc="([^"]+)"[^>]*>\s*</script>', re.I)
asset_refs = re.compile(r'(?<![\w/.-])(?:(?:media|fonts)/)?[\w-]+\.(?:webp|png|jpg|woff2)\b')


def data_url(path):
    mime = mimetypes.guess_type(path)[0]
    data = base64.b64encode(path.read_bytes()).decode("ascii")
    return f"data:{mime};base64,{data}"


def embed_assets(text):
    def replace(match):
        image = SOURCE / match.group()
        return data_url(image) if image.is_file() else match.group()
    return asset_refs.sub(replace, text)


def build(page):
    markup = page.read_text()
    local_scripts = scripts.findall(markup)
    markup = scripts.sub("", markup)
    markup = embed_assets(markup)
    markup = styles.sub(lambda m: "<style>\n" + embed_assets((SOURCE / m[1]).read_text()) + "\n</style>", markup)
    blocks = []
    if page.name in {"index.html", "reference.html"}:
        previews = {path.stem: data_url(path) for path in sorted((SOURCE / "media").glob("*.webp"))
                    if (SOURCE / (path.stem + ".html")).is_file()
                    and (page.name == "index.html" or path.stem in {"macos", "iphone", "web-admin"})}
        blocks.append("window.ATLAS_PREVIEWS=" + json.dumps(previews) + ";")
    for script in local_scripts:
        code = embed_assets((SOURCE / script).read_text())
        blocks.append(code.replace("</script", r"<\/script"))
    license_text = (SOURCE / "fonts" / "OFL.txt").read_text()
    markup = markup.replace("</head>", '<script type="text/plain" id="font-license">\n' + license_text + '</script>\n</head>')
    return markup.replace("</body>", "<script>\n" + "\n;\n".join(blocks) + "\n</script>\n</body>")


if __name__ == "__main__":
    OUTPUT.mkdir(parents=True, exist_ok=True)
    pages = sorted(SOURCE.glob("*.html"))
    for page in pages:
        (OUTPUT / page.name).write_text(build(page))
    with ZipFile(OUTPUT.with_suffix(".zip"), "w", compression=ZIP_DEFLATED) as archive:
        for page in pages:
            archive.write(OUTPUT / page.name, arcname=page.name)
    print(f"{len(pages)} self-contained HTML files exported to {OUTPUT}")
