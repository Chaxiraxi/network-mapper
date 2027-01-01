"""Render the fixed privacy policy Markdown to static HTML without rewriting prose."""
import argparse
from html import escape
from pathlib import Path
import re
import unicodedata


def anchor(text):
    ascii_text = unicodedata.normalize("NFKD", text).encode("ascii", "ignore").decode()
    return re.sub(r"[^a-z0-9]+", "-", ascii_text.lower()).strip("-")


def inline(text):
    pattern = r"\*\*([^*]+)\*\*|\[([^\]]+)\]\(((?:https://|mailto:)[^\s()]+)\)"
    parts = []
    previous = 0
    for token in re.finditer(pattern, text):
        parts.append(escape(text[previous:token.start()]))
        bold, label, url = token.groups()
        parts.append(f"<strong>{escape(bold)}</strong>" if bold else f'<a href="{escape(url)}">{escape(label)}</a>')
        previous = token.end()
    parts.append(escape(text[previous:]))
    return "".join(parts)


def render(markdown):
    blocks = re.split(r"\r?\n\s*\r?\n", markdown.strip())
    if not blocks[0].startswith("# "):
        raise ValueError("Le titre Markdown est obligatoire")
    title = blocks[0][2:]
    toc, article = [], [f'<h1 id="privacy-title">{inline(title)}</h1>']
    for block in blocks[1:]:
        if block.startswith("## "):
            heading = block[3:]
            ident = anchor(heading)
            toc.append(f'<li><a href="#{ident}">{inline(heading)}</a></li>')
            article.append(f'<h2 id="{ident}">{inline(heading)}</h2>')
        elif block.startswith("- "):
            rows = block.splitlines()
            if not all(line.startswith("- ") for line in rows):
                raise ValueError("Bloc de liste non pris en charge")
            article.append("<ul>\n" + "\n".join(f"<li>{inline(line[2:])}</li>" for line in rows) + "\n</ul>")
        elif block.startswith("Mise à jour le 1er janvier 2027"):
            article.append(f'<p class="privacy-date"><time datetime="2027-01-01">{inline(block)}</time></p>')
        else:
            article.append(f"<p>{inline(block)}</p>")
    nav = "\n".join(toc)
    main = "\n".join(article)
    return f"""<!doctype html>
<html lang="fr">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="theme-color" content="#fafbfc">
<meta name="color-scheme" content="light dark">
<meta name="referrer" content="no-referrer">
<title>{escape(title)}</title>
<script src="./assets/theme.js?v=0.2.2"></script>
<link rel="stylesheet" href="./assets/app.css?v=0.10.3">
<link rel="stylesheet" href="./assets/confidentialite.css?v=0.10.3">
</head>
<body>
<a class="privacy-skip" href="#privacy-title">Lire la politique</a>
<header class="masthead"><a class="brand" href="./">Network Mapper</a></header>
<main class="privacy-layout">
<nav class="privacy-plan privacy-plan-desktop" aria-label="Sommaire"><strong>Sommaire</strong><ol>
{nav}
</ol></nav>
<details class="privacy-plan privacy-plan-mobile"><summary>Sommaire</summary><nav aria-label="Sommaire"><ol>
{nav}
</ol></nav></details>
<article class="privacy-article" aria-labelledby="privacy-title">
{main}
</article>
</main>
</body>
</html>
"""


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("markdown", type=Path)
    parser.add_argument("html", type=Path)
    args = parser.parse_args()
    args.html.write_text(render(args.markdown.read_text(encoding="utf-8-sig")), encoding="utf-8", newline="\n")


if __name__ == "__main__":
    main()
