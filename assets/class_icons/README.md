# Black Desert class-icon templates

These PNG templates are rendered from the official Pearl Abyss class SVGs
listed on the Black Desert NA/EU class page.

Source URL pattern:

```text
https://static.pearlcdn.com/asset/portal/bdo_naeu/contents/img/classes/class_{id}/class_icon.svg
```

`manifest.json` maps every official class ID and display name to its packaged
PNG template. The OCR script normalizes the silhouette before comparing it, so
the whitespace and render size of these source PNGs do not affect matching.

When Pearl Abyss releases a new class, add its current official class ID, name,
and PNG template to this directory and `manifest.json`.
