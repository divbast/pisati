// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package tokenizer splits text into the tokens a full-text index holds:
// words, and in Chinese, Japanese and Korean text each character and each
// pair of neighbouring characters, as Lucene's CJK analyzer does.
//
// [Tokens] folds text before it cuts it: NFKC, which folds full-width and
// half-width forms, then full case folding, then NFKC again, then the
// removal of the marks [IgnoredMarks] names, the tatweel, variation
// selectors and the Hangul fillers, then NFKC once more, so that runes a
// removed one kept apart compose. It cuts on the folded text, and gives
// each token the byte offsets of the original characters it came from,
// so that a highlight marks what the reader wrote. It has no stop words and no stemming.
//
// [Register] makes the tokenizer available to SQLite's FTS5 on one
// connection, as [Name]. An index built under another [Fingerprint],
// which names the [Version] and the Unicode tables it reads, must be
// built again. The package imports nothing of the program that uses it.
package tokenizer
