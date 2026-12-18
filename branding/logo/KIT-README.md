# Artisan logo kit

The Artisan "A" mark (variant 1, Arch). It is drawn on the same 7×7 grid as the DeveloperPrince DP mark.

## Colours
- Navy `#203072`: outer A, wordmark
- Teal `#69CCCC`: inner arch, accent bar
- Slate `#4A5A8C`: "by DeveloperPrince" line on light backgrounds
- Font: Outfit (ExtraBold 800 / Medium 500). The text in the SVG files is converted to outlines, so you don't need the font installed.

## Folders
- `svg/`: vector masters (best for web and print). `-white-bg` has a solid white background, no suffix is transparent, and `-on-dark` is a white/teal version for dark backgrounds.
- `png/transparent`, `png/white-background`, `png/on-dark-transparent`: each logo at three widths (the file name says the pixel width).
- `favicon/`: drop-in favicon set (transparent). The Apple touch icon and the maskable icon use a white background because iOS and Android need a solid background for those.
- `favicon/white-background/`: the same favicon files on white.

Every favicon PNG is pixel-exact: each grid square lands on whole pixels, so the icons stay sharp at 16 and 32 px.
`favicon.svg` switches the navy to white when the browser uses a dark theme.

## HTML (place the favicon files at the site root)
```html
<link rel="icon" href="/favicon.ico" sizes="48x48">
<link rel="icon" href="/favicon.svg" type="image/svg+xml">
<link rel="apple-touch-icon" href="/apple-touch-icon.png">
<link rel="manifest" href="/site.webmanifest">
<meta name="theme-color" content="#203072">
```

## Clear space
Keep at least one grid square (1/7 of the mark's width) clear around the logo. The files already include that margin.
