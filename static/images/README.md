# CheckMatey branding assets

Vector redraw of the approved house and two aligned checks. Exact palette: #202F50, #F47860, #359E9E, white. Website logos have outlined text (DejaVu Sans Bold).

Copy this directory into your static assets at `/static/images/`. Merge the example manifest with your existing manifest rather than replacing existing scope/start URL settings blindly.

```html
<link rel="icon" href="/static/images/favicon.svg" type="image/svg+xml">
<link rel="alternate icon" href="/static/images/favicon.ico" sizes="any">
<link rel="apple-touch-icon" href="/static/images/apple-touch-icon.png">
<link rel="manifest" href="/static/images/manifest.webmanifest">
<meta name="theme-color" content="#202F50">
```

Apple and maskable assets have opaque square backgrounds; platforms apply their own masks. Maskable artwork is inset. Android assets target the existing web/PWA application, not native Android adaptive-icon XML. No deployment or application files have been changed. Test installation on real iOS and Android devices.
