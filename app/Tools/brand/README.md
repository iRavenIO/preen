# app/Tools/brand

The drawing of Preen's mark, a raven, and the script that turns it into Swift code.

## Files

| File | What it does |
|---|---|
| `raven-path.py` | Prints the strokes of the drawing as Swift path calls |

## How to use it

From the root of the repository:

```sh
python3 app/Tools/brand/raven-path.py
python3 app/Tools/brand/raven-path.py --straight
```

It prints to the screen and changes no file. By default the bird is mirrored, with the beak to the left.
`--straight` keeps the direction of the drawing.

Copy the numbers into `app/Sources/PreenUI/PreenMark.swift`. The app icon does not use them:
`app/Tools/make-icon.swift` reads the drawings in `design/iraven`.

## Rules

- The script holds the path data of the drawing itself.
- One unit is the 430 box of the drawing. The origin is the middle of the bird, and y grows downward.

## Depends on

Python 3 and its standard library. `PreenMark.swift` holds its output.

## Test

Run it and compare the output with `PreenMark.swift`. There is no automated test.
