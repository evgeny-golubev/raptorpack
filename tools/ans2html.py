"""Turns raptorpack's picture frames (.ans) into an HTML page.

Usage: ans2html.py full|trim FRAME.ans... > page.html. trim shortens long runs
of empty rows. See docs/raptorpack/developing.md, Pictures.
"""
import html, re, sys
import os

# The pond's 2 x 4 pixel glyphs, read from its table, since fonts lack most of them.
_GO = os.path.join(os.path.dirname(__file__), '..', 'internal', 'plugins', 'pond', 'glyphs.go')
_TABLE = open(_GO).read().split('[256]rune{')[1].split('}')[0]
GLYPHS = {int(r, 16): n for n, r in enumerate(re.findall(r'0x[0-9A-Fa-f]+', _TABLE)) if int(r, 16) != 0x20}

BASE = ['#1c1f26', '#ff6b6b', '#3fbf6f', '#e6b450', '#5fafff', '#c792ea', '#39bae6', '#abb2bf',
        '#8a8a8a', '#ff8787', '#6fd98f', '#ffd173', '#87c7ff', '#d7a8ff', '#73d0ff', '#ffffff']
FG, BG, PANEL = '#d8dee9', '#0d1016', '#141820'


def xterm(n):
    if n < 16:
        return BASE[n]
    if n < 232:
        n -= 16
        lv = [0, 95, 135, 175, 215, 255]
        return '#%02x%02x%02x' % (lv[n // 36], lv[n // 6 % 6], lv[n % 6])
    v = 8 + (n - 232) * 10
    return '#%02x%02x%02x' % (v, v, v)


def colour(codes, i):
    if codes[i + 1] == 5:
        return xterm(codes[i + 2]), i + 3
    r, g, b = codes[i + 2:i + 5]
    return '#%02x%02x%02x' % (r, g, b), i + 5


def octant(mask):
    rects = ''.join('<rect x="%d" y="%d" width="1.02" height="1.02"/>' % (n % 2, n // 2) for n in range(8) if mask >> n & 1)
    return '<svg class="o" viewBox="0 0 2 4" preserveAspectRatio="none">%s</svg>' % rects


def cell(ch):
    if ord(ch) < 128:
        return html.escape(ch)
    if ord(ch) in GLYPHS:
        return octant(GLYPHS[ord(ch)])
    return '<i class="c">%s</i>' % html.escape(ch)


def cells(text):
    return ''.join(cell(ch) for ch in text)


def convert(text):
    st = {}
    out = []
    for part in re.split(r'(\x1b\[[0-9;]*m)', text):
        m = re.fullmatch(r'\x1b\[([0-9;]*)m', part)
        if m:
            codes = [int(c) for c in m.group(1).split(';') if c != ''] or [0]
            i = 0
            while i < len(codes):
                c = codes[i]
                if c == 0: st = {}
                elif c == 1: st['b'] = 1
                elif c == 2: st['d'] = 1
                elif c == 3: st['i'] = 1
                elif c == 4: st['u'] = 1
                elif c == 7: st['r'] = 1
                elif c == 22: st.pop('b', None); st.pop('d', None)
                elif c == 23: st.pop('i', None)
                elif c == 24: st.pop('u', None)
                elif c == 27: st.pop('r', None)
                elif 30 <= c <= 37: st['fg'] = BASE[c - 30]
                elif 90 <= c <= 97: st['fg'] = BASE[c - 82]
                elif c == 39: st.pop('fg', None)
                elif 40 <= c <= 47: st['bg'] = BASE[c - 40]
                elif 100 <= c <= 107: st['bg'] = BASE[c - 92]
                elif c == 49: st.pop('bg', None)
                elif c in (38, 48):
                    col, i = colour(codes, i)
                    st['fg' if c == 38 else 'bg'] = col
                    continue
                i += 1
            continue
        if not part:
            continue
        fg, bg = st.get('fg', FG), st.get('bg')
        if st.get('r'):
            fg, bg = (bg or PANEL), fg
        css = ['color:' + fg]
        if bg: css.append('background:' + bg)
        if st.get('b'): css.append('font-weight:bold')
        if st.get('d'): css.append('opacity:.55')
        if st.get('i'): css.append('font-style:italic')
        if st.get('u'): css.append('text-decoration:underline')
        out.append('<span style="%s">%s</span>' % (';'.join(css), cells(part)))
    return ''.join(out)


def panel(path, trim):
    lines = open(path, encoding='utf-8').read().split('\n')
    if trim:
        blank = lambda l: not re.sub(r'\x1b\[[0-9;]*m', '', l).strip()
        kept = []
        for l in lines:
            if blank(l) and kept and blank(kept[-1]) and kept[-2:] and blank(kept[-2]):
                continue
            kept.append(l)
        lines = kept
    return '<pre>%s</pre>' % convert('\n'.join(lines))


if __name__ == '__main__':
    trim = sys.argv[1] == 'trim'
    panels = ''.join('<div class="p">%s</div>' % panel(p, trim) for p in sys.argv[2:])
    print('''<!doctype html><meta charset="utf-8"><style>
html,body{margin:0;background:%s}
body{display:inline-flex;gap:22px;padding:22px}
.p{background:%s;border-radius:14px;padding:18px 20px}
.o{display:inline-block;width:1ch;height:1.22em;vertical-align:top;fill:currentColor}
.c{display:inline-block;width:1ch;font-style:normal;text-align:center;overflow:visible}
pre{margin:0;font:15px/1.22 Menlo,monospace;color:%s}
</style>%s''' % (BG, PANEL, FG, panels))
