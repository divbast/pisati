# Changelog

## 1.0.0-rc.1 (2027-01-02)


### ⚠ BREAKING CHANGES

* **config:** the health and metrics port listens on 127.0.0.1 by default. To read it from another container, set PISATI_SERVER_INTERNAL_LISTEN=:8081.
* **store:** a database or a backup made before this change cannot be used. Pisati refuses it.

### Features

* **config:** close the health and metrics port by default ([#233](https://github.com/pisati-platform/pisati/issues/233)) ([10ff923](https://github.com/pisati-platform/pisati/commit/10ff9231dc5d165272a440c55342950b143ab615))
* **image:** put the licence texts in the image ([#235](https://github.com/pisati-platform/pisati/issues/235)) ([b21e167](https://github.com/pisati-platform/pisati/commit/b21e1674c507d09b40fc4718795d5ffeeb8e1748))
* publish signed release candidates ([#237](https://github.com/pisati-platform/pisati/issues/237)) ([6155ca3](https://github.com/pisati-platform/pisati/commit/6155ca367b111d20a1ed66bb78dc135262a1bac0))


### Code Refactoring

* **store:** start the schema from one migration ([#234](https://github.com/pisati-platform/pisati/issues/234)) ([f5c2484](https://github.com/pisati-platform/pisati/commit/f5c248479f885b0817702bb43ac824ecf39d6c7e))
