// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths

// wrapper runs after Temml, in the same script, so the script's value is
// the function it returns: render(tex, display, maxSize, maxSizePt,
// maxExpand). It builds a fresh options object on every call, so nothing
// one call sets reaches the next. Temml reads maxSize only as an array,
// [em, pt]: a number there is ignored.
const wrapper = `(function(){var t=module.exports;return function(tex,display,maxSize,maxSizePt,maxExpand){` +
	`return t.renderToString(tex,{displayMode:display,throwOnError:true,trust:false,annotate:true,` +
	`maxSize:[maxSize,maxSizePt],maxExpand:maxExpand});};})()`
