# Third-party notices: console frontend

The console frontend under `web/` bundles the third-party npm packages and
static assets below into `web/dist`. Each listed npm package ships runtime code
or styles in the production bundle (63 JS packages with rendered modules in the
Vite/Rollup output, `tailwindcss` preflight CSS emitted into `web/dist/assets/*.css`,
and 2 Fontsource font packages loaded through `web/src/styles/fonts.css`).
The primitives under `web/src/components/ui/` are hand-authored directly on Radix UI,
`class-variance-authority`, `clsx`, and `tailwind-merge` (not copied from shadcn/ui).

Non-dev packages excluded because nothing from them enters `web/dist`:
- unused declaration `@tanstack/react-table` and its transitive `@tanstack/table-core` and `typescript`;
- compile-time-only type packages `@standard-schema/spec`, `@types/react`, `@types/react-dom`, and `csstype`;
- transitive runtime packages fully eliminated by tree-shaking: `@radix-ui/react-arrow`, `@radix-ui/react-use-rect`, `@radix-ui/rect`, `cookie-es`, `detect-node-es`, `isbot`, `seroval`, and `seroval-plugins`.

## Bundled npm packages

| Package | Version | License | Copyright |
| --- | --- | --- | --- |
| @deepseek-ai/cordis | 4.3.0 | MIT | Copyright (c) 2021-present Shigma |
| @deepseek-ai/cosmokit | 1.11.0 | MIT | Copyright (c) 2021-present Shigma |
| @floating-ui/core | 1.8.0 | MIT | Copyright (c) 2021-present Floating UI contributors |
| @floating-ui/dom | 1.8.0 | MIT | Copyright (c) 2021-present Floating UI contributors |
| @floating-ui/react-dom | 2.1.9 | MIT | Copyright (c) 2021-present Floating UI contributors |
| @floating-ui/utils | 0.2.12 | MIT | Copyright (c) 2021-present Floating UI contributors |
| @fontsource/geist-mono | 5.3.0 | OFL-1.1 | Copyright 2024 The Geist Project Authors (https://github.com/vercel/geist-font.git) |
| @fontsource/geist-sans | 5.3.0 | OFL-1.1 | Copyright (C) 2023 Vercel, made in collaboration with basement.studio |
| @radix-ui/primitive | 1.2.0 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-collection | 1.2.0 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-compose-refs | 1.1.5 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-context | 1.3.0 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-dialog | 1.3.1 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-direction | 1.2.0 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-dismissable-layer | 1.2.1 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-dropdown-menu | 2.2.1 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-focus-guards | 1.2.0 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-focus-scope | 1.3.1 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-id | 1.1.4 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-menu | 2.2.1 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-popover | 1.3.1 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-popper | 1.4.0 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-portal | 1.2.0 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-presence | 1.1.11 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-primitive | 2.2.0 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-roving-focus | 1.2.1 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-slot | 1.5.0 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-tabs | 1.2.1 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-toggle | 1.2.1 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-toggle-group | 1.2.1 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-tooltip | 1.4.1 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-use-callback-ref | 1.1.5 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-use-controllable-state | 1.3.0 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-use-effect-event | 0.0.5 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-use-is-hydrated | 0.1.3 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-use-layout-effect | 1.1.4 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-use-size | 1.1.5 | MIT | Copyright (c) 2022 WorkOS |
| @radix-ui/react-visually-hidden | 1.2.13 | MIT | Copyright (c) 2022 WorkOS |
| @tanstack/history | 1.162.5 | MIT | Copyright (c) 2021-present Tanner Linsley |
| @tanstack/query-core | 5.108.1 | MIT | Copyright (c) 2021-present Tanner Linsley |
| @tanstack/react-query | 5.108.1 | MIT | Copyright (c) 2021-present Tanner Linsley |
| @tanstack/react-router | 1.170.46 | MIT | Copyright (c) 2021-present Tanner Linsley |
| @tanstack/react-store | 0.11.2 | MIT | Copyright (c) 2021 Tanner Linsley |
| @tanstack/router-core | 1.171.39 | MIT | Copyright (c) 2021-present Tanner Linsley |
| @tanstack/store | 0.11.2 | MIT | Copyright (c) 2021 Tanner Linsley |
| aria-hidden | 1.2.6 | MIT | Copyright (c) 2017 Anton Korzunov |
| class-variance-authority | 0.7.1 | Apache-2.0 | Copyright 2022 Joe Bell |
| clsx | 2.1.1 | MIT | Copyright (c) Luke Edwards <luke.edwards05@gmail.com> (lukeed.com) |
| get-nonce | 1.0.1 | MIT | Copyright (c) 2020 Anton Korzunov |
| html-parse-stringify | 4.0.1 | MIT | Copyright (c) 2025 Henrik Joreteg <henrik@joreteg.com>; Copyright (c) 2026-present i18next (https://github.com/i18next) |
| i18next | 27.2.2 | MIT | Copyright (c) 2011-present i18next |
| lucide-react | 1.77.0 | ISC | Copyright (c) 2026 Lucide Icons and Contributors; Feather-derived icons (MIT): Copyright (c) 2013-present Cole Bemis |
| react | 19.3.1 | MIT | Copyright (c) Meta Platforms, Inc. and affiliates |
| react-dom | 19.3.1 | MIT | Copyright (c) Meta Platforms, Inc. and affiliates |
| react-error-boundary | 6.1.7 | MIT | Copyright (c) 2020 Brian Vaughn |
| react-i18next | 18.0.3 | MIT | Copyright (c) 2015-present i18next |
| react-remove-scroll | 2.7.2 | MIT | Copyright (c) 2017 Anton Korzunov |
| react-remove-scroll-bar | 2.3.8 | MIT | No copyright notice in the package; MIT as declared in its package.json |
| react-style-singleton | 2.2.3 | MIT | Copyright (c) 2017 Anton Korzunov |
| scheduler | 0.28.0 | MIT | Copyright (c) Meta Platforms, Inc. and affiliates |
| tailwind-merge | 3.7.3 | MIT | Copyright (c) 2021 Dany Castillo |
| tailwindcss | 4.3.5 | MIT | Copyright (c) Tailwind Labs, Inc. |
| tslib | 2.9.1 | 0BSD | Copyright (c) Microsoft Corporation |
| use-callback-ref | 1.3.3 | MIT | Copyright (c) 2017 Anton Korzunov |
| use-sidecar | 1.1.3 | MIT | Copyright (c) 2017 Anton Korzunov |
| use-sync-external-store | 1.7.0 | MIT | Copyright (c) Meta Platforms, Inc. and affiliates |

## Third-party static assets

The 7 SVG icons under `web/public/icons/` (`claudecode-color.svg`, `codex-glyph.svg` adapted from `codex-color.svg` with its white background tile removed, `deepseek-color.svg`, `minimax-color.svg`, `openai.svg`, `qwen-color.svg`, and `zhipu-color.svg`) are sourced from `lobehub/lobe-icons` (`https://github.com/lobehub/lobe-icons`) and copied into `web/dist/icons/`.

- License: MIT
- Copyright: Copyright (c) 2023 LobeHub

## License texts

### Apache License Version 2.0 (class-variance-authority)

Licensed under the Apache License, Version 2.0 (the "License"); you may not use this file except in compliance with the License. You may obtain a copy of the License at `http://www.apache.org/licenses/LICENSE-2.0`. Unless required by applicable law or agreed to in writing, software distributed under the License is distributed on an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied. See the License for the specific language governing permissions and limitations under the License.

### MIT License (lobe-icons, Feather-derived Lucide icons, and MIT npm packages)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"), to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions: The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software. THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

### ISC License (lucide-react) and 0BSD (tslib)

Permission to use, copy, modify, and/or distribute this software for any purpose with or without fee is hereby granted, provided that the above copyright notice and this permission notice appear in all copies. THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

(0BSD for `tslib` grants the same permission without requiring the copyright or permission notice to be repeated in copies.)

### SIL Open Font License Version 1.1 (@fontsource/geist-sans, @fontsource/geist-mono)

SIL OPEN FONT LICENSE Version 1.1 - 26 February 2007

PREAMBLE: The goals of the Open Font License (OFL) are to stimulate worldwide development of collaborative font projects, to support the font creation efforts of academic and linguistic communities, and to provide a free and open framework in which fonts may be shared and improved in partnership with others. The OFL allows the licensed fonts to be used, studied, modified and redistributed freely as long as they are not sold by themselves. The fonts, including any derivative works, can be bundled, embedded, redistributed and/or sold with any software provided that any reserved names are not used by derivative works. The fonts and derivatives, however, cannot be released under any other type of license. The requirement for fonts to remain under this license does not apply to any document created using the fonts or their derivatives.

DEFINITIONS: "Font Software" refers to the set of files released by the Copyright Holder(s) under this license and clearly marked as such. This may include source files, build scripts and documentation. "Reserved Font Name" refers to any names specified as such after the copyright statement(s). "Original Version" refers to the collection of Font Software components as distributed by the Copyright Holder(s). "Modified Version" refers to any derivative made by adding to, deleting, or substituting -- in part or in whole -- any of the components of the Original Version, by changing formats or by porting the Font Software to a new environment. "Author" refers to any designer, engineer, programmer, technical writer or other person who contributed to the Font Software.

PERMISSION AND CONDITIONS: Permission is hereby granted, free of charge, to any person obtaining a copy of the Font Software, to use, study, copy, merge, embed, modify, redistribute, and sell modified and unmodified copies of the Font Software, subject to the following conditions: (1) Neither the Font Software nor any of its individual components, in Original or Modified Versions, may be sold by itself. (2) Original or Modified Versions of the Font Software may be bundled, redistributed and/or sold with any software, provided that each copy contains the above copyright notice and this license. These can be included either as stand-alone text files, human-readable headers or in the appropriate machine-readable metadata fields within text or binary files as long as those fields can be easily viewed by the user. (3) No Modified Version of the Font Software may use the Reserved Font Name(s) unless explicit written permission is granted by the corresponding Copyright Holder. This restriction only applies to the primary font name as presented to the users. (4) The name(s) of the Copyright Holder(s) or the Author(s) of the Font Software shall not be used to promote, endorse or advertise any Modified Version, except to acknowledge the contribution(s) of the Copyright Holder(s) and the Author(s) or with their explicit written permission. (5) The Font Software, modified or unmodified, in part or in whole, must be distributed entirely under this license, and must not be distributed under any other license. The requirement for fonts to remain under this license does not apply to any document created using the Font Software.

TERMINATION: This license becomes null and void if any of the above conditions are not met.

DISCLAIMER: THE FONT SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT OF COPYRIGHT, PATENT, TRADEMARK, OR OTHER RIGHT. IN NO EVENT SHALL THE COPYRIGHT HOLDER BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, INCLUDING ANY GENERAL, SPECIAL, INDIRECT, INCIDENTAL, OR CONSEQUENTIAL DAMAGES, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
