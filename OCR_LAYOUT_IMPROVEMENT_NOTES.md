# OCR Layout Improvement Notes

These notes describe a possible future improvement to the scoreboard layout
detection. They are not implemented yet.

## Current numeric-column behavior

The parser uses fixed percentages of the full screenshot width to estimate the
position of every numeric column.

For a 1920-pixel-wide screenshot, this produces positions such as:

```text
Enemy Kill = 1920 x 0.277 = x position 532
Death      = 1920 x 0.326 = x position 626
Damage     = 1920 x 0.422 = x position 810
```

The parser detects the `Family Name` header, but it does not use the detected
numeric headers to determine the numeric-column positions. Those positions come
from `COLUMN_X_RATIOS`.

This works when screenshots use the expected layout. It can become inaccurate
when a screenshot is cropped, ultrawide, or uses a different UI scale.

For example, suppose 200 pixels are cropped from the left side:

```text
Original Enemy Kill position: 532
Position after cropping:      332
```

The new image width is 1720 pixels, so the current calculation predicts:

```text
1720 x 0.277 = 476
```

The number is actually near x position 332, so the parser may search in the
wrong place.

## Suggested numeric-column improvement

Keep `COLUMN_X_RATIOS` as the initial guess, then inspect where OCR actually
found vertical stacks of numeric values:

```text
Player A        10      3      150K
Player B         8      5      120K
Player C        12      2      180K
                 ^      ^        ^
              stack  stack    stack
```

Those stacks indicate the real column centers in the current screenshot. The
parser can adjust its expected positions to align with them.

For example:

```text
Initial Enemy Kill guess: 476
Detected number stack:     332
Position correction:      -144
Adjusted position:         332
```

The adjustment should account for both:

- Horizontal offset: all columns moved left or right.
- Horizontal scale: columns are closer together or farther apart.

The adjustment should only be accepted when several reliable detections from
different parts of the table agree. Otherwise, the parser should retain the
current fixed-ratio positions.

In simple terms:

```text
Current:
"The column must be at this position."

Suggested:
"The column should be near this position. Let me use the detected numbers to
 correct the position for this screenshot."
```

## Current class-icon behavior

The class-icon crop is always 28 by 28 pixels (`14` pixels on each side of the
expected center). The specialization crop similarly uses a fixed size.

This does not adapt to screenshot resolution:

```text
1080p screenshot: icon is about 28 x 28 -> works
2160p screenshot: icon is about 56 x 56 -> captures only the center
720p screenshot:  icon is about 18 x 18 -> includes excess background
```

## Suggested class-icon improvement

The parser already estimates the distance between player rows. Use that
distance to scale the icon and specialization crops:

```text
Row distance 50 pixels  -> icon crop about 28 pixels
Row distance 100 pixels -> icon crop about 56 pixels
Row distance 33 pixels  -> icon crop about 18 pixels
```

This makes the crop follow the actual scoreboard UI size instead of assuming a
particular resolution.

An empty or nearly empty icon crop should be marked as ambiguous. It should not
be passed into class matching or default to a specialization.

## Optional missing-row improvement

Currently, a row is initially discovered using either its family name or its
`time_survived` value. If OCR misses both, the player can be omitted entirely.

After estimating the distance between rows, the parser could generate every
expected row position between the first and last detected row and run the crop
recognizers on those positions. This would give a missing player another chance
to be detected.

## Suggested implementation order

1. Scale class and specialization crops using detected row spacing.
2. Reject empty icon crops as ambiguous.
3. Keep the existing numeric-column ratios as the layout template.
4. Detect numeric-value stacks and use them to adjust the template per image.
5. Fall back to the original ratios when the adjustment is uncertain.
6. Draw the adjusted column centers on annotated images for debugging.
7. Test resized, cropped, and ultrawide versions of labeled screenshots.

The core idea is to keep the existing layout as a reliable starting point, then
adjust it only when the current screenshot provides enough evidence.
