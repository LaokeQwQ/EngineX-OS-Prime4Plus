# Unbounded, cut down for the Web Console

`pkg/webui/index.html` carries a part of the typeface Unbounded as a base64 WOFF2
in its `@font-face` line; the sign-in page (`pkg/webui/server.go`) uses the same
line. Nothing is loaded from another address.

- **Copyright**: Copyright 2022 The Unbounded Project Authors
  (https://github.com/googlefonts/unbounded)
- **Licence**: SIL Open Font License, Version 1.1, see `OFL.txt`. The licence names
  no Reserved Font Name.
- **What was cut**: one weight (720 of the variable font) and 129 characters: Latin
  letters with the accents of English and Spanish, digits and common signs. About
  12 KB. Chinese text uses the device's own font.
- **Used for**: names, titles and buttons. Text to read uses the system font.
