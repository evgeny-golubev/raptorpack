"""Turns captures of Rex blocks (`rex capture --format=html`) into a page for
Chromium, for tools/pictures.sh.

Usage: pictures.py page CAPTURE... > PAGE.html
       pictures.py same CAPTURE CELLS

same exits 0 when CAPTURE shows the cells of CELLS: a row a line, a cell
"CHARACTER FOREGROUND BACKGROUND", tabs between cells.
"""
import html, os, re, sys

LUA = os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', 'lua', 'raptorpack', 'pond_sprites.lua')

BASE = ['#1c1f26', '#ff6b6b', '#3fbf6f', '#e6b450', '#5fafff', '#c792ea', '#39bae6', '#abb2bf',
        '#8a8a8a', '#ff8787', '#6fd98f', '#ffd173', '#87c7ff', '#d7a8ff', '#73d0ff', '#ffffff']
FG, BG, PANEL = '#d8dee9', '#0d1016', '#141820'
W, H = 9, 19  # a cell, in CSS pixels


def xterm(n):
    if n < 16:
        return BASE[n]
    if n < 232:
        n -= 16
        lv = [0, 95, 135, 175, 215, 255]
        return '#%02x%02x%02x' % (lv[n // 36], lv[n // 6 % 6], lv[n % 6])
    v = 8 + (n - 232) * 10
    return '#%02x%02x%02x' % (v, v, v)


def octants():
    """The character of each 2 x 4 pixel mask, which fonts mostly lack."""
    table = open(LUA, encoding='utf-8').read().split('M.glyphs = {')[1].split('}')[0]
    chars = [bytes(int(b) for b in re.findall(r'\\(\d+)', s)).decode() for s in re.findall(r'"([^"]*)"', table)]
    assert len(chars) == 256, len(chars)
    return {ch: mask for mask, ch in enumerate(chars) if ch != ' '}


# Box lines as paths, so that they meet between rows and columns.
X, Y = W / 2, H / 2
LINES = {
    '─': 'M0 %gH%d' % (Y, W), '│': 'M%g 0V%d' % (X, H), '╶': 'M%g %gH%d' % (X, Y, W), '╴': 'M0 %gH%g' % (Y, X),
    '╭': 'M%g %dV%gQ%g %g %d %g' % (X, H, Y + X, X, Y, W, Y), '╮': 'M%g %dV%gQ%g %g 0 %g' % (X, H, Y + X, X, Y, Y),
    '╰': 'M%g 0V%gQ%g %g %d %g' % (X, Y - X, X, Y, W, Y), '╯': 'M%g 0V%gQ%g %g 0 %g' % (X, Y - X, X, Y, Y),
    '━': 'M0 %gH%d' % (Y, W),
}


def cell(ch, masks):
    if ch in LINES:
        return '<svg viewBox="0 0 %d %d"><path d="%s" stroke-width="%s"/></svg>' % (W, H, LINES[ch], 3 if ch == '━' else 1.5)
    if ch == '░':
        return '<svg viewBox="0 0 1 1" preserveAspectRatio="none"><path d="M0 0H1V1H0z" class="f" opacity=".3"/></svg>'
    if ch in masks:
        d = ''.join('M%d %dh1v1h-1z' % (n % 2, n // 2) for n in range(8) if masks[ch] >> n & 1)
        return '<svg viewBox="0 0 2 4" preserveAspectRatio="none" shape-rendering="crispEdges"><path d="%s" class="f"/></svg>' % d
    return '<i>%s</i>' % html.escape(ch)


def runs(path):
    """The capture's (text, style) runs; its divs aren't nested in the outer one."""
    text = open(path, encoding='utf-8').read().strip('\n')
    text = re.sub(r'^<div[^>]*>|</div>$', '', text)
    for m in re.finditer(r'<div style="display: inline;([^"]*)">(.*?)</div>|([^<]+)', text, re.S):
        yield html.unescape(m.group(2) or m.group(3) or ''), m.group(1) or ''


def shown(style):
    """The style; Rex writes reverse video as a filter, which can't fill a cell without a background."""
    if 'filter: invert' not in style:
        return style
    parts = dict(re.findall(r'([\w-]+): ([^;]+);', style))
    fg, bg = parts.pop('color', FG), parts.pop('background-color', PANEL)
    del parts['filter']
    return ''.join('%s: %s;' % kv for kv in {**parts, 'color': bg, 'background-color': fg}.items())


def panel(path, masks):
    out = []
    for text, style in runs(path):
        body = ''.join(ch if ch == ' ' or ch == '\n' or ch.isascii() and ch.isalnum() else cell(ch, masks) for ch in text)
        out.append('<span style="%s">%s</span>' % (shown(style), body) if style else body)
    return '<pre>%s</pre>' % ''.join(out).rstrip()


def colour(style, name):
    m = re.search(r'(?:^|;)%s: rgb\((\d+), (\d+), (\d+)\)' % name, style)
    return '#%02x%02x%02x' % tuple(int(v) for v in m.groups()) if m else '-'


def cells(path):
    rows = [[]]
    for text, style in runs(path):
        for ch in text:
            if ch == '\n':
                rows.append([])
            else:
                blank = ch == ' '
                rows[-1].append(ch if blank else ' '.join((ch, colour(style, 'color'), colour(style, 'background-color'))))
    return ['\t'.join(row).rstrip() for row in rows]


def main():
    if sys.argv[1] == 'same':
        want = [line.rstrip() for line in open(sys.argv[3], encoding='utf-8').read().split('\n')]
        got = cells(sys.argv[2])
        while want and not want[-1]:
            want.pop()
        while got and not got[-1]:
            got.pop()
        sys.exit(0 if got == want else 1)
    masks = octants()
    panels = ''.join('<div class="p">%s</div>' % panel(p, masks) for p in sys.argv[2:])
    palette = ''.join('--vt-palette-%d:%s;' % (n, xterm(n)) for n in range(256))
    print('''<!doctype html><meta charset="utf-8"><style>
:root{%s}
html,body{margin:0;background:%s}
body{display:inline-flex;gap:22px;padding:22px}
.p{background:%s;border-radius:14px;padding:18px 20px}
pre{margin:0;font:15px/%dpx Menlo,monospace;color:%s;font-variant-ligatures:none}
i,svg{display:inline-block;width:%dpx;height:%dpx;vertical-align:top}
i{font-style:normal;text-align:center;white-space:pre}
svg{fill:none;stroke:currentColor}
.f{fill:currentColor;stroke:none}
pre{letter-spacing:calc(%dpx - 1ch)}
</style>%s''' % (palette, BG, PANEL, H, FG, W, H, W, panels))


if __name__ == '__main__':
    main()
