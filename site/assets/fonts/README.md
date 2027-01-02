# Font

Headings are set in Comum Sans, the typeface of the logo (spec 012, Layout). The site loads the font from itself, so a reader's browser asks no other host.

| File | Source | Version | SHA-256 of the file | License |
| --- | --- | --- | --- | --- |
| `ComumSans-Bold.woff2` | `TTF/ComumSans-Bold.ttf` from "Comum Sans - Free Font" by Eliza Raquel Souza, [behance.net/elizxsouza](https://www.behance.net/elizxsouza); its SHA-256 is `a43684b5b4660b5111baeccaf54f1e6d062ebf48b028fc0ef56dcaaec7171426` | 1.000 | `3f8bfad0dc674b837615df2339d20702627de2c3ccaa860572b4523e0ca6274b` | SIL Open Font License 1.1, [../../licenses/comum-sans.txt](../../licenses/comum-sans.txt) |

The file is the TrueType font packed as WOFF2 with fontTools 4.69.1 and brotli 1.2.1: `TTFont(path, recalcTimestamp=False, recalcBBoxes=False)`, then `flavor = "woff2"`. The table `DSIG` is left out, because its signature holds only for the bytes of the TrueType file. Nothing else is changed. The font names its copyright and its license in its own `name` table.
