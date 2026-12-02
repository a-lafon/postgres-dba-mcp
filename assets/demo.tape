# README demo of Postgres Steward: an incident on production, three Claude Code questions on the Pagila sample database.
# Prerequisites, done before running `vhs demo.tape`:
#   - Pagila (pagila-v3.1.0; master needs PostgreSQL 18) loaded in a PostgreSQL 17 with hypopg and
#     pg_stat_statements; pg_stat_statements must be in shared_preload_libraries;
#   - the server's role created from `postgres-steward-mcp role --table public.film --table public.category
#     --table public.film_category --table public.inventory --table public.rental --table public.payment`;
#     customer must stay closed to the role: scene 2 depends on it;
#   - ~/pagila holds a .mcp.json registering the server as "postgres-steward", a .claude/settings.json
#     allowing mcp__postgres-steward, and a CLAUDE.md (the demo project's own instructions) that reads, word for word:
#       Answer in one or two short sentences of plain prose. No lists, no tables, no headings, no code blocks.
#     It only shortens Claude's prose so that each scene fits the frame; tool outputs are untouched;
#   - the incident is staged and stays in place for the whole recording: one session (application_name
#     billing-api) holds an open transaction that ran
#     UPDATE customer SET email = 'mary.smith@example.org' WHERE customer_id = 1; a second session
#     (support-backoffice) waits on the same row with UPDATE customer SET active = 0 WHERE customer_id = 1.
# Run vhs from a clean environment (env -i HOME=... USER=... LOGNAME=... PATH=... vhs demo.tape), not from
# inside a Claude Code session (USER/LOGNAME are needed for the sign-in to be found).
# While Claude works, the recording is paused (Hide) for a fixed 60 s and resumes on the finished answer
# (Wait+Screen cannot detect the end: it reads the top rows of the buffer, not the scrolled view).
# --settings claudeMdExcludes keeps the machine owner's ~/.claude/CLAUDE.md out of the demo session
# (--setting-sources project does not); ~/pagila/CLAUDE.md is still loaded.
# Height 1210: the smallest that holds scene 1 (question, lock report, answer) with the font size kept.
# Questions 1 and 2 share one session (question 2 refers to question 1); Claude Code is restarted, hidden,
# before question 3 so that the scene opens on its header.
#
# Post-processing (vhs writes raw.gif, 1640x1210). The published GIF adds, under the terminal, a band with one
# caption per scene, and an amber frame around the line each scene is about:
#   python3 assets/demo-overlays.py      # writes cap1..3.png and box1..3.png (needs rsvg-convert)
#   ffmpeg -i raw.gif -i cap1.png -i cap2.png -i cap3.png -i box1.png -i box2.png -i box3.png -filter_complex \
#     "[0]crop=1640:1186:0:0,pad=1640:1256:0:0:color=0x1e3b36[b];[b][1]overlay=enable='lt(t,12.9)'[c1];
#      [c1][2]overlay=enable='between(t,12.9,23.56)'[c2];[c2][3]overlay=enable='gte(t,23.56)'[c3];
#      [c3][4]overlay=enable='between(t,5.3,12.9)'[d1];[d1][5]overlay=enable='between(t,16.5,23.56)'[d2];
#      [d2][6]overlay=enable='gte(t,29.9)',split[x][y];[x]palettegen=max_colors=256:stats_mode=diff[p];
#      [y][p]paletteuse=dither=none:diff_mode=rectangle" assets/demo.gif
# The crop drops the 24 px bottom margin and the band takes its place. The times and the frame positions were
# measured on the take that is published: scene 2 starts at 12.9 s and scene 3 at 23.56 s, and the answers are
# complete at 4.64 s, 15.8 s and 29.2 s. Claude's answers differ from one take to the next, so measure them again
# after a new recording (ffmpeg -i raw.gif -vf "select='gt(scene,0.02)',showinfo" -f null -) and adjust both
# the command above and the positions in demo-overlays.py.

Output raw.gif

Set Shell "bash"
Set Width 1640
Set Height 1210
Set FontSize 26
Set Padding 32
Set Margin 24
Set MarginFill "#1e3b36"
Set WindowBar Colorful
Set BorderRadius 10
Set TypingSpeed 25ms
Set Framerate 25

Hide
Type `cd ~/pagila && clear && DISABLE_AUTOUPDATER=1 CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION=false claude --model sonnet --effort medium --permission-mode manual --verbose --setting-sources project --settings '{"claudeMdExcludes":["**/.claude/CLAUDE.md"]}' --strict-mcp-config --mcp-config .mcp.json`
Enter
Wait+Screen@60s /effort/
Sleep 3s
Show

Sleep 1s
Type "Something is stuck on the customer table. What is blocking it?"
Sleep 500ms
Enter
Sleep 1500ms
Hide
Sleep 60s
Show
Sleep 8s

Sleep 500ms
Type "Show me the row it is updating."
Sleep 500ms
Enter
Sleep 1500ms
Hide
Sleep 60s
Show
Sleep 8s

Hide
Type "/exit"
Enter
Sleep 3s
Type `clear && DISABLE_AUTOUPDATER=1 CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION=false claude --model sonnet --effort medium --permission-mode manual --verbose --setting-sources project --settings '{"claudeMdExcludes":["**/.claude/CLAUDE.md"]}' --strict-mcp-config --mcp-config .mcp.json`
Enter
Wait+Screen@60s /effort/
Sleep 3s
Show

Sleep 1s
Type "Would an index speed up SELECT * FROM rental WHERE return_date IS NULL? Test it without creating it."
Sleep 500ms
Enter
Sleep 1500ms
Hide
Sleep 60s
Show
Sleep 8s
