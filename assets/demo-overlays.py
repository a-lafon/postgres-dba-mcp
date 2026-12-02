"""Writes the overlays of the README demo: one caption band and one highlight frame per scene.

Used by the post-processing described at the top of assets/demo.tape. Needs rsvg-convert.
"""

import subprocess

W, H, BAND_Y = 1640, 1256, 1186
AMBER, CREAM, GREEN = "#e39a2d", "#ece4d4", "#1e3b36"

CAPTIONS = {
    1: f"billing-api sent email = <tspan fill='{AMBER}'>'mary.smith@example.org'</tspan>. "
    f"The agent sees email = <tspan fill='{AMBER}'>$1</tspan>.",
    2: "Ask for the row. PostgreSQL refuses: the role cannot read that table.",
    3: "Test an index without creating it.",
}
# x, y, width, height of the frame, measured on the published take.
FRAMES = {1: (133, 268, 782, 34), 2: (133, 451, 1452, 156), 3: (133, 573, 1027, 34)}

for n in (1, 2, 3):
    x, y, w, h = FRAMES[n]
    svgs = {
        "cap": f"<rect x='0' y='{BAND_Y}' width='{W}' height='{H - BAND_Y}' fill='{GREEN}'/>"
        f"<text x='{W // 2}' y='{BAND_Y + 36}' text-anchor='middle' dominant-baseline='middle' "
        f"font-family='Menlo' font-size='28' fill='{CREAM}' xml:space='preserve'>{CAPTIONS[n]}</text>",
        "box": f"<rect x='{x}' y='{y}' width='{w}' height='{h}' rx='8' fill='{AMBER}' fill-opacity='0.10' "
        f"stroke='{AMBER}' stroke-width='3'/>",
    }
    for kind, body in svgs.items():
        svg = f"<svg xmlns='http://www.w3.org/2000/svg' width='{W}' height='{H}'>{body}</svg>"
        subprocess.run(["rsvg-convert", "-o", f"{kind}{n}.png"], input=svg.encode(), check=True)
