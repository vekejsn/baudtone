"""Check relative links and assets in the assembled Pages artifact, offline."""
from html.parser import HTMLParser
from pathlib import Path
import re
from urllib.parse import unquote, urlsplit


class Page(HTMLParser):
    def __init__(self, path):
        super().__init__()
        self.ids = set()
        self.links = []
        self.feed(path.read_text(encoding="utf-8"))
        self.close()

    def has_anchor(self, fragment):
        if fragment in self.ids or unquote(fragment) in self.ids:
            return True
        # rustdoc highlights a source range using the two line IDs.
        lines = re.fullmatch(r"(\d+)-(\d+)", fragment)
        return lines and all(line in self.ids for line in lines.groups())

    def handle_starttag(self, tag, attrs):
        for key, value in attrs:
            if not value:
                continue
            if key == "id" or (tag == "a" and key == "name"):
                self.ids.add(value)
            if key in ("href", "src") and not urlsplit(value).scheme:
                self.links.append(value)


root = Path("build/docs").resolve()
pages = {path: Page(path) for path in root.rglob("*.html")}
errors = []
for path, page in pages.items():
    for link in page.links:
        url = urlsplit(link)
        if url.netloc:
            continue
        dest = (path.parent / unquote(url.path)).resolve() if url.path else path
        if dest.is_relative_to(root) and dest.is_file():
            if not url.fragment or dest not in pages or pages[dest].has_anchor(url.fragment):
                continue
        errors.append(f"{path.relative_to(root)}: {link}")
if errors:
    raise SystemExit("Broken local links:\n" + "\n".join(errors))
print(f"Verified local links in {len(pages)} HTML pages.")
