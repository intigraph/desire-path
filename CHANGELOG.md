# Changelog

## [0.20.0](https://github.com/intigraph/desire-path/compare/v0.19.2...v0.20.0) (2026-12-29)


### Features

* **ingest:** confirm AGY completion storage before emitting receipts ([#131](https://github.com/intigraph/desire-path/issues/131)) ([776fb52](https://github.com/intigraph/desire-path/commit/776fb52f8475aa3e14607990b0bcc77bb5d22b75))
* **source:** ingest normalized agy tool completions ([#129](https://github.com/intigraph/desire-path/issues/129)) ([adf6b64](https://github.com/intigraph/desire-path/commit/adf6b644797d13a3c81ce66ff73429c8ba52be42))

## [0.19.2](https://github.com/intigraph/desire-path/compare/v0.19.1...v0.19.2) (2026-12-26)


### Bug Fixes

* **hook:** refuse linked calls and retain partial writes for an hour ([#127](https://github.com/intigraph/desire-path/issues/127)) ([efbb218](https://github.com/intigraph/desire-path/commit/efbb218cf4ed334cae3abb5061912f2957ac1179))

## [0.19.1](https://github.com/intigraph/desire-path/compare/v0.19.0...v0.19.1) (2026-12-26)


### Bug Fixes

* **hook:** count unfinished spool bytes and reject linked drain directories ([#124](https://github.com/intigraph/desire-path/issues/124)) ([a9e07b2](https://github.com/intigraph/desire-path/commit/a9e07b277149a93d1d29e331c36707c115ee3f87))
* **ingest:** mark Claude subagents and allow larger transcript records ([#126](https://github.com/intigraph/desire-path/issues/126)) ([31aec15](https://github.com/intigraph/desire-path/commit/31aec151ea6238f9ceb46c3ad30b69e3a3f1ca1e))

## [0.19.0](https://github.com/intigraph/desire-path/compare/v0.18.0...v0.19.0) (2026-12-26)


### Features

* **privacy:** response retention and serve exposure ([0657d04](https://github.com/intigraph/desire-path/commit/0657d040f338700824b6cc99a8ef35ff094ac4b2))


### Bug Fixes

* capture and redaction follow-ups ([#120](https://github.com/intigraph/desire-path/issues/120)) ([8c22526](https://github.com/intigraph/desire-path/commit/8c2252637a3694ecb11c05e96eb39f83d732fbb1))
* **prune:** never drop more response text than the retention asks for ([#122](https://github.com/intigraph/desire-path/issues/122)) ([a1d43c1](https://github.com/intigraph/desire-path/commit/a1d43c1e91e40a472272ead03b22c6fd87f059ca))

## [0.18.0](https://github.com/intigraph/desire-path/compare/v0.17.1...v0.18.0) (2026-12-25)


### Features

* **hook:** put the call down and store it after the hook has returned ([4ceccbe](https://github.com/intigraph/desire-path/commit/4ceccbef5cbd5138534b96639b809c9a681a4386))
* **hook:** put the call down and store it after the hook has returned ([e48d8ac](https://github.com/intigraph/desire-path/commit/e48d8acf6145a925a7a78d558b9a1b349d87e98c))


### Bug Fixes

* **hook:** keep the spool private and let refused calls hold nothing up ([abe571a](https://github.com/intigraph/desire-path/commit/abe571a70c997fa72de564bdd9224dd46ecdcac7))

## [0.17.1](https://github.com/intigraph/desire-path/compare/v0.17.0...v0.17.1) (2026-12-25)


### Bug Fixes

* **cli:** no hook creates or migrates the store; add dp migrate ([c4ece20](https://github.com/intigraph/desire-path/commit/c4ece2009f9b92b372b596d02fa111c678dbefc0))
* **hook:** hand ingest the real store, so late turns are filled in ([585f89b](https://github.com/intigraph/desire-path/commit/585f89ba9604bfaa033098e80a6109b07b975f8b))
* **hook:** hand ingest the real store, so late turns are filled in ([8b5bcd0](https://github.com/intigraph/desire-path/commit/8b5bcd0cf3248049e1d2dd8b21ca48f49d0adfc8))
* **readuse:** body flags, indirect parts, job join and header redaction ([8f03f62](https://github.com/intigraph/desire-path/commit/8f03f62e252499fd0a613742ae29498d18691a80))
* **readuse:** pure output filters after a read keep it a read ([b5efd03](https://github.com/intigraph/desire-path/commit/b5efd038da8bb8189d758b1736ef876bcd34a674))
* **readuse:** pure output filters after a read keep it a read ([de82a9e](https://github.com/intigraph/desire-path/commit/de82a9efb7d492e1736d90a51cb29dc0162efda6))
* **store:** migrations are atomic and never run under the hook limit ([f840b52](https://github.com/intigraph/desire-path/commit/f840b52581d0b501bce22f6b1171fb38ff7c0153))
* **store:** migrations are atomic and never run under the hook limit ([14368d1](https://github.com/intigraph/desire-path/commit/14368d1fa96b3db31c2c2a49f23e34f5ba52789e))

## [0.17.0](https://github.com/intigraph/desire-path/compare/v0.16.0...v0.17.0) (2026-12-25)


### Features

* **entity-use:** job attribution, Quipu read inputs and an entity-use export ([b1b7045](https://github.com/intigraph/desire-path/commit/b1b70452180341973a6448da3763956d3e5fb17c))
* **hook:** fit the Codex rollout wait inside the hook limit, document it ([79a8956](https://github.com/intigraph/desire-path/commit/79a8956e6c276f0f63a7d50e733a3914bf81dbb6))
* **hook:** one total 1s time limit for the tool-call hook, count misses ([0eb5751](https://github.com/intigraph/desire-path/commit/0eb5751e713a4b694211b7efd55fbb6c1d12ea47))
* **hook:** one total time limit for the tool-call hook, count misses ([48966f2](https://github.com/intigraph/desire-path/commit/48966f26004003c8226c7f09ec4558029ffcb175))
* **ingest:** withhold private tools' text, redact credentials, serve on loopback ([49dc8af](https://github.com/intigraph/desire-path/commit/49dc8af0995f0d6ea2b36726e6a88313837a3197))


### Bug Fixes

* **hook:** count partial and abandoned-adoption misses, refresh pins ([f36c8e8](https://github.com/intigraph/desire-path/commit/f36c8e8435be5328f68d3221d940e669b75c898e))
* **hook:** decide hook mode before the limit, classify remote open failures ([f7fe45b](https://github.com/intigraph/desire-path/commit/f7fe45b82f30b1f9ad47805506017890810fa2f2))
* **knowledge:** refresh source witnesses for root.go and config.go ([913993a](https://github.com/intigraph/desire-path/commit/913993aee75eb7026e6dce42c39e4e6115c7db96))
* **readuse:** classify a shell call as a read only on a positive allowlist match ([093a722](https://github.com/intigraph/desire-path/commit/093a722097827732d7b27d98c97bd37cb40a1785))
* **readuse:** document the read allowlist and refresh the config.go witness ([458ae65](https://github.com/intigraph/desire-path/commit/458ae65ac3f5ce8c9f301f112185d1169fface5b))
* **readuse:** exclude shell writes from reads, close redaction gaps, keep no input for a remote store ([b91d51d](https://github.com/intigraph/desire-path/commit/b91d51da2f6dc62ba91635ba0b2be5b768c7f112))
* **redact:** scope curl flags, redact whole cookie values, cover direct writes ([3c4d343](https://github.com/intigraph/desire-path/commit/3c4d3430e7681a301c51069a7853cdbd79566683))
* **redact:** use input rules for stored inputs and prepare every desire write ([ea859a8](https://github.com/intigraph/desire-path/commit/ea859a8e777bfa7d7976fa8c667cd150fe896eea))

## [0.16.0](https://github.com/intigraph/desire-path/compare/v0.15.7...v0.16.0) (2026-12-25)


### Features

* **codex:** record every Codex tool call from PostToolUse ([169d1f6](https://github.com/intigraph/desire-path/commit/169d1f6d4b9cdc5c6fb54521dcf5702f708cb57d))
* **codex:** record every Codex tool call from PostToolUse ([66bc380](https://github.com/intigraph/desire-path/commit/66bc3805885060eead5ce483c15e6774a3e53e2f))

## [0.15.7](https://github.com/intigraph/desire-path/compare/v0.15.6...v0.15.7) (2026-12-24)


### Bug Fixes

* **store:** wait for a locked database instead of losing the record ([692989b](https://github.com/intigraph/desire-path/commit/692989bf3045aeea50797b6f77511c4535d6fa01))
* **store:** wait for a locked database instead of losing the record ([9a680f3](https://github.com/intigraph/desire-path/commit/9a680f3d4d05f5c57e1ba21904bd76d86e42b0da))


### Performance Improvements

* **store:** read only the session's own failures when looking for a recovery ([3eb48c2](https://github.com/intigraph/desire-path/commit/3eb48c2c51cb53d4c6a84a421d42fdae4372e15e))
* **store:** read only the session's own failures when looking for a recovery ([0a34982](https://github.com/intigraph/desire-path/commit/0a34982bf881cd1fd5c2d9e9a87e3c121a319256))

## [0.15.6](https://github.com/intigraph/desire-path/compare/v0.15.5...v0.15.6) (2026-12-24)


### Bug Fixes

* **ingest:** fill in a tool call's turn once the transcript has it ([00ba71a](https://github.com/intigraph/desire-path/commit/00ba71a8dd6a8feefaafc0983e98a395c2083e91))
* **ingest:** fill in a tool call's turn once the transcript has it ([a11781e](https://github.com/intigraph/desire-path/commit/a11781e74d2ebab78b804ae29587ad7275946492))

## [0.15.5](https://github.com/intigraph/desire-path/compare/v0.15.4...v0.15.5) (2026-12-23)


### Bug Fixes

* **ingest:** read only the last week of failures when looking for a recovery ([45cdcf6](https://github.com/intigraph/desire-path/commit/45cdcf69dab4f3aefc5aa78445b058848a9d4f19))
* **ingest:** read only the last week of failures when looking for a recovery ([df55d75](https://github.com/intigraph/desire-path/commit/df55d75e5a453540966f09bd6d473a4d18984294))

## [0.15.4](https://github.com/intigraph/desire-path/compare/v0.15.3...v0.15.4) (2026-12-23)


### Bug Fixes

* **ingest:** read only new transcript lines on each tool call ([256da02](https://github.com/intigraph/desire-path/commit/256da026abf5c98af5dc3f460a5f3661686b8f06))
* **ingest:** read only new transcript lines on each tool call ([6ed7b75](https://github.com/intigraph/desire-path/commit/6ed7b7589fc43a2137a4d1880c4e29c57c7874f7))

## [0.15.3](https://github.com/intigraph/desire-path/compare/v0.15.2...v0.15.3) (2026-12-23)


### Bug Fixes

* **ingest:** stop scanning the whole history on every tool call ([a2d64ca](https://github.com/intigraph/desire-path/commit/a2d64cad6f4d56336c4692b93fac3f0e979d7a7b))
* **ingest:** stop scanning the whole history on every tool call ([8c1165e](https://github.com/intigraph/desire-path/commit/8c1165eecc3099f2132d17a47c46cfc27f78146d))

## [0.15.2](https://github.com/intigraph/desire-path/compare/v0.15.1...v0.15.2) (2026-12-21)


### Bug Fixes

* **release:** warn and skip apt dispatch when the token is missing ([#89](https://github.com/intigraph/desire-path/issues/89)) ([86cdcfb](https://github.com/intigraph/desire-path/commit/86cdcfb79a82747c0ab4caba37195bcd0401dada))

## [0.15.1](https://github.com/intigraph/desire-path/compare/v0.15.0...v0.15.1) (2026-12-21)


### Bug Fixes

* **release:** notify scbrown/apt after GoReleaser publishes ([#86](https://github.com/intigraph/desire-path/issues/86)) ([a7009e8](https://github.com/intigraph/desire-path/commit/a7009e8f8267e701a09098cd605062c035af614b))

## [0.15.0](https://github.com/intigraph/desire-path/compare/v0.14.4...v0.15.0) (2026-12-20)


### Features

* **recoveries:** keep corrected arguments and derive wrong-argument ([#80](https://github.com/intigraph/desire-path/issues/80)) ([bacf0b5](https://github.com/intigraph/desire-path/commit/bacf0b5f13c6d5578ce000cff624bc0b7f19af8c))

## [0.14.4](https://github.com/intigraph/desire-path/compare/v0.14.3...v0.14.4) (2026-12-13)


### Bug Fixes

* **pendant:** publish no aliases and no operational directive ([388076e](https://github.com/intigraph/desire-path/commit/388076ea88b33c5f600d23180a5081fd9349499f))
* **pendant:** publish no aliases and no operational directive ([49af178](https://github.com/intigraph/desire-path/commit/49af1780dbbac987ac7a2198e4d94c7a3f9d7869))

## [0.14.3](https://github.com/intigraph/desire-path/compare/v0.14.2...v0.14.3) (2026-12-13)


### Bug Fixes

* **release:** bind repository pendant publication and verification to intigraph ([03408f5](https://github.com/intigraph/desire-path/commit/03408f5189fd6b25be47f005df7042f4e97fd939))
* **release:** bind repository pendant publication and verification to intigraph ([e87354a](https://github.com/intigraph/desire-path/commit/e87354a3b97bbffe5243f13def7dbe3aea0ca5c8))

## [0.14.2](https://github.com/intigraph/desire-path/compare/v0.14.1...v0.14.2) (2026-12-12)


### Bug Fixes

* **hooks:** read claude ingest evidence from the timestamp index ([#79](https://github.com/intigraph/desire-path/issues/79)) ([a0b1b40](https://github.com/intigraph/desire-path/commit/a0b1b40c915c24eccf2af29d0c3add09b8bd3ed5))

## [0.14.1](https://github.com/intigraph/desire-path/compare/v0.14.0...v0.14.1) (2026-12-05)


### Bug Fixes

* **ingest:** retain normalized command shapes with error evidence ([#76](https://github.com/intigraph/desire-path/issues/76)) ([313e303](https://github.com/intigraph/desire-path/commit/313e303bfb872d0eb45e40989177b671148a1a46))

## [0.14.0](https://github.com/intigraph/desire-path/compare/v0.13.0...v0.14.0) (2026-12-03)


### Features

* **analyze:** surface command shapes and argument expectations ([#74](https://github.com/intigraph/desire-path/issues/74)) ([04501bb](https://github.com/intigraph/desire-path/commit/04501bb468b74c450148578f2ca0e7aed9874eca))

## [0.13.0](https://github.com/intigraph/desire-path/compare/v0.12.3...v0.13.0) (2026-11-28)


### Features

* **feedback:** capture explicit capability desire categories ([043d273](https://github.com/intigraph/desire-path/commit/043d273beae84470224e04f5ebc8f87eb15a46fc))
* **feedback:** capture explicit capability desire categories ([4336428](https://github.com/intigraph/desire-path/commit/433642873a983c1217f5551f5aecf257f68b069e))
* **feedback:** scrub grouped summary fields before serialization ([f55b1e2](https://github.com/intigraph/desire-path/commit/f55b1e2862cdf54bb4a7ca12b6dfcdc81b4fdac0))


### Bug Fixes

* **feedback:** refresh categorized source interface witness ([2e71f1c](https://github.com/intigraph/desire-path/commit/2e71f1c282f9b3779f8035f037d3290ae6410263))
* **hooks:** keep logging opt-in and unify bundle host path ([81afa75](https://github.com/intigraph/desire-path/commit/81afa756fc9ecf427823fdaf0392f0f87aa137ee))
* **hooks:** resolve signpost evidence from configured shanty root ([e919f2e](https://github.com/intigraph/desire-path/commit/e919f2ed2588d5d2bad0dc64f897ecd511d9751a))
* **hooks:** share configured signpost evidence log path ([3d01738](https://github.com/intigraph/desire-path/commit/3d017381266c01b41d252335685e28fb8699f11e))

## [0.12.3](https://github.com/intigraph/desire-path/compare/v0.12.2...v0.12.3) (2026-11-28)


### Bug Fixes

* **share:** surface the failing tool's stderr when a publish command fails ([0b1ed0a](https://github.com/intigraph/desire-path/commit/0b1ed0a42b47559351153be9ccbeb66a54e75108))
* **share:** surface the failing tool's stderr when a publish command fails ([776462d](https://github.com/intigraph/desire-path/commit/776462d458154b5e163632effa84d4e02cd647e7))

## [0.12.2](https://github.com/intigraph/desire-path/compare/v0.12.1...v0.12.2) (2026-11-05)


### Documentation

* use Tambo installer links and exclude legacy tracker state ([#65](https://github.com/intigraph/desire-path/issues/65)) ([4d4e925](https://github.com/intigraph/desire-path/commit/4d4e9256b40b8aad5d0c2c01f569d4e2747fa9b6))

## [0.12.1](https://github.com/intigraph/desire-path/compare/v0.12.0...v0.12.1) (2026-11-05)


### Bug Fixes

* require pinned embedding providers in repository shares ([#63](https://github.com/intigraph/desire-path/issues/63)) ([6e11b87](https://github.com/intigraph/desire-path/commit/6e11b87c433f51d2f9f0a8223d9a6f7795dc8cbe))

## [0.12.0](https://github.com/intigraph/desire-path/compare/v0.11.1...v0.12.0) (2026-11-04)


### Features

* **share:** publish pendant entities under w3id.org/intigraph names ([#60](https://github.com/intigraph/desire-path/issues/60)) ([5cedafc](https://github.com/intigraph/desire-path/commit/5cedafc4135543dc439ef60634bf16ff8a94b701))

## [0.11.1](https://github.com/intigraph/desire-path/compare/v0.11.0...v0.11.1) (2026-11-01)


### Bug Fixes

* **ci:** check tracker-free pull request titles on edits ([#57](https://github.com/intigraph/desire-path/issues/57)) ([659067e](https://github.com/intigraph/desire-path/commit/659067e1730459a85a52e757d8a8e1f2ebe338fe))
* **share:** admit tracked agent-file aliases and export the policy catalogue ([#59](https://github.com/intigraph/desire-path/issues/59)) ([61efd3f](https://github.com/intigraph/desire-path/commit/61efd3fa08fc7787c9ff4f37be40bd716416e5cd))

## [0.11.0](https://github.com/intigraph/desire-path/compare/v0.10.1...v0.11.0) (2026-10-29)


### Features

* **cli:** dp prime per the stack prime contract ([#52](https://github.com/intigraph/desire-path/issues/52)) ([a9de7f0](https://github.com/intigraph/desire-path/commit/a9de7f0e6d981e9814901abd4cbaf64793993f6b))


### Bug Fixes

* **docs:** refresh README witnesses after visual integration ([#55](https://github.com/intigraph/desire-path/issues/55)) ([5541d1e](https://github.com/intigraph/desire-path/commit/5541d1e2029e69730a4f8cc10e5423fc81299e06))

## [0.10.1](https://github.com/intigraph/desire-path/compare/v0.10.0...v0.10.1) (2026-10-25)


### Bug Fixes

* report sanitized failure-family reason counts ([07f9b88](https://github.com/intigraph/desire-path/commit/07f9b88aef964aa2bfb6c543a34cbd8b2591f857))

## [0.10.0](https://github.com/intigraph/desire-path/compare/v0.9.0...v0.10.0) (2026-10-23)


### Features

* add verified installer and concise stack guide ([#39](https://github.com/intigraph/desire-path/issues/39)) ([9697a89](https://github.com/intigraph/desire-path/commit/9697a89c2550e49870eb63911dc2df0b64fae209))


### Bug Fixes

* ingest Codex Stop hooks over stdin ([#41](https://github.com/intigraph/desire-path/issues/41)) ([d04736b](https://github.com/intigraph/desire-path/commit/d04736ba7056aec2b7792f1fd01862308105a551))

## [0.9.0](https://github.com/scbrown/desire-path/compare/v0.8.0...v0.9.0) (2026-10-21)


### Features

* add repository knowledge pendant source ([#40](https://github.com/scbrown/desire-path/issues/40)) ([b7d80d8](https://github.com/scbrown/desire-path/commit/b7d80d888d6a38c33aaa0cc2048dd6bec5ad42c7))


### Bug Fixes

* bound failure-family reports and identify source windows ([#37](https://github.com/scbrown/desire-path/issues/37)) ([f742fea](https://github.com/scbrown/desire-path/commit/f742fea0e10d33c211825d775a9d3d696b1a4452))
* gate pendant verification on publisher admission (aegis-ro425e.16.8) ([#43](https://github.com/scbrown/desire-path/issues/43)) ([14fe773](https://github.com/scbrown/desire-path/commit/14fe77316560756e870fc664462cb57f5e9c1bbb))
* use resolved release tag for pendant verification ([#42](https://github.com/scbrown/desire-path/issues/42)) ([b6eb1b7](https://github.com/scbrown/desire-path/commit/b6eb1b79c2bc558bfa95d3b35f8d1b467399a592))

## [0.8.0](https://github.com/scbrown/desire-path/compare/v0.7.1...v0.8.0) (2026-10-16)


### Features

* **ingest:** capture Bash programs and masked output errors ([#32](https://github.com/scbrown/desire-path/issues/32)) ([38e5381](https://github.com/scbrown/desire-path/commit/38e538155a4330a911c5af523edc6aeed46ebac3))

## [0.7.1](https://github.com/scbrown/desire-path/compare/v0.7.0...v0.7.1) (2026-10-11)


### Bug Fixes

* open local failure-family reports read-only ([#26](https://github.com/scbrown/desire-path/issues/26)) ([06ef02c](https://github.com/scbrown/desire-path/commit/06ef02c33b8de171f656c19295ccbc5b760f5dc9))

## [0.7.0](https://github.com/scbrown/desire-path/compare/v0.6.0...v0.7.0) (2026-10-11)


### Features

* measure bounded rolling failure families ([#23](https://github.com/scbrown/desire-path/issues/23)) ([6daa72e](https://github.com/scbrown/desire-path/commit/6daa72e24fe557466500c33e68abad81b02011a0))


### Bug Fixes

* require diagnostic evidence for missing command needs ([#25](https://github.com/scbrown/desire-path/issues/25)) ([680fe4d](https://github.com/scbrown/desire-path/commit/680fe4df4c337f914ec184afad5c9d753fd618d5))

## [0.6.0](https://github.com/scbrown/desire-path/compare/v0.5.0...v0.6.0) (2026-10-08)


### Features

* **signpost:** collect prospective payload adoption separately ([#21](https://github.com/scbrown/desire-path/issues/21)) ([3eb9a29](https://github.com/scbrown/desire-path/commit/3eb9a29c69d3b68ea892f83f391d7ea7020ae068))

## [0.5.0](https://github.com/scbrown/desire-path/compare/v0.4.0...v0.5.0) (2026-10-08)


### Features

* **hooks:** dp hooks bundle|install|uninstall|status for Claude AND Codex ([#18](https://github.com/scbrown/desire-path/issues/18)) ([7ad703f](https://github.com/scbrown/desire-path/commit/7ad703f054bb4ab06944fdbd444c870ada2dde63))
