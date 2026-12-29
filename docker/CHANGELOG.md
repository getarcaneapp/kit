## docker/v0.4.5

### Bug fixes

* stop a crash when a fast log stream is closed([4c302f5](https://github.com/getarcaneapp/kit/commit/4c302f5d139892e360ae81ce0e31889926ea1d1d) by @Kyle Mendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.4.4...docker/v0.4.5

## docker/v0.4.4

### Bug fixes

* count an already removed container as stopped and removed([ecf8bd9](https://github.com/getarcaneapp/kit/commit/ecf8bd9facd7b18068c5eaeca1a913bc76bc4279) by @Kyle Mendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.4.3...docker/v0.4.4

## docker/v0.4.3

### Bug fixes

* bump dependencies([4b00d17](https://github.com/getarcaneapp/kit/commit/4b00d173460cb3f7d5c3b5fc386837312e441c39) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.4.2...docker/v0.4.3

## docker/v0.4.2

### Bug fixes

* bump dependencies([286d771](https://github.com/getarcaneapp/kit/commit/286d77196590f9b19bbe1f5af10bfcc275e3b290) by @kmendell)
* interrupt idle TTY log reads on cancellation([dc033f2](https://github.com/getarcaneapp/kit/commit/dc033f2fe933c12026dcee8497d6b08c1a3cc145) by @kmendell)
* return daemon stream errors after draining log output([fca0cdd](https://github.com/getarcaneapp/kit/commit/fca0cdd613fe5c9abe8b03fe929b2870c378d301) by @kmendell)
* isolate nested volume metadata across cache readers([bb1a4f9](https://github.com/getarcaneapp/kit/commit/bb1a4f95b6937c6284e240ead7c9f2e1e701a7b5) by @kmendell)
* retain root when finding nested mounts([2d6883b](https://github.com/getarcaneapp/kit/commit/2d6883b71c4f39ec977715b099c5c3c296bcc098) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.4.1...docker/v0.4.2

## docker/v0.4.1

### Other

* use kit.Option for cached volume usage([eef47a6](https://github.com/getarcaneapp/kit/commit/eef47a6d74e0c6426cce2543b789ee5ad0f91ed5) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.4.0...docker/v0.4.1

## docker/v0.4.0

### New features

* expose public types directly from the root package([06ad239](https://github.com/getarcaneapp/kit/commit/06ad239e3ae05d578aa275a93335a4105aa9ad20) by @kmendell)

### Bug fixes

* bump dependencies([26cf381](https://github.com/getarcaneapp/kit/commit/26cf381290096eead565587e37e816bae8f75b1b) by @kmendell)

### Other

* switch test assertions to go-openapi/testify v2([c1abb0a](https://github.com/getarcaneapp/kit/commit/c1abb0aecc5f21a10e08cf8bcaafc91dc21f9c4a) by @kmendell)
* standardize import aliases([681eab7](https://github.com/getarcaneapp/kit/commit/681eab7f58249bec8c0632f79435906d79a448f8) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.3.8...docker/v0.4.0

## docker/v0.3.8

### Bug fixes

* bump dependencies([f0b7b7f](https://github.com/getarcaneapp/kit/commit/f0b7b7fd59c144390be741bdbf7bafdc39e0ae2a) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.3.7...docker/v0.3.8

## docker/v0.3.7

### Bug fixes

* update moby api to 1.57.1 and client to 0.6.4([6624e59](https://github.com/getarcaneapp/kit/commit/6624e590b3a7ac89bd65cc5614a364af3bdab7f6) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.3.6...docker/v0.3.7

## docker/v0.3.6

### Bug fixes

* stop caller deadlines from ending shared volume usage refreshes([45b7913](https://github.com/getarcaneapp/kit/commit/45b7913e07896b795a2d9373a76b70a41f0a8523) by @Kyle Mendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.3.5...docker/v0.3.6

## docker/v0.3.5

### Bug fixes

* bump deps([402d3a1](https://github.com/getarcaneapp/kit/commit/402d3a139ec3a783447f54a294e3c561109df625) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.3.4...docker/v0.3.5

## docker/v0.3.4

### Other

* replace global volume usage cache with VolumeUsageCache and deduplicate helpers([0b17285](https://github.com/getarcaneapp/kit/commit/0b172854db87f2d0de38628fee4dc8e1e8de1cf0) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.3.3...docker/v0.3.4

## docker/v0.3.3

### Bug fixes

* bump docker/moby deps([74c7bbe](https://github.com/getarcaneapp/kit/commit/74c7bbeea90555426f17a59976d6e0ae174ccaed) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.3.2...docker/v0.3.3

## docker/v0.3.2

### Bug fixes

* reject mount subpaths that escape the mount([6082ef2](https://github.com/getarcaneapp/kit/commit/6082ef2d72f05efab42c03453ffb13ccf156d3bc) by @kmendell)
* cap log line length in ReadLogLines([b666a39](https://github.com/getarcaneapp/kit/commit/b666a398c01eb6339c379751ae8cfa5d0ee6849d) by @kmendell)
* stream snapshot logs instead of buffering per stream([80d1109](https://github.com/getarcaneapp/kit/commit/80d11092f952fe42147cb7b3d445ca07e0ff1138) by @kmendell)
* require an io.ReadCloser in StreamMultiplexedLogs([9e0386d](https://github.com/getarcaneapp/kit/commit/9e0386d231cd4874f2872ba6480b1e85d06810d7) by @kmendell)
* discard exec output when no writer is set([3386f94](https://github.com/getarcaneapp/kit/commit/3386f943e3f1b27e4957754925e6231b387beddd) by @kmendell)
* keep bind propagation when mirroring mounts([7d1da76](https://github.com/getarcaneapp/kit/commit/7d1da76f6938afb269ac184e50bfed85ca61a5ea) by @kmendell)
* decode repaired inspect payloads with json v1 semantics([136026b](https://github.com/getarcaneapp/kit/commit/136026b200d07b719c43b207ef13233c27ca789c) by @kmendell)
* resolve zero stats sample time to now before storing([f0f9c86](https://github.com/getarcaneapp/kit/commit/f0f9c8658582623878e8b0f7aa61e31e406cdbbd) by @kmendell)
* encode invalid utf-8 instead of dropping json frames([aab6970](https://github.com/getarcaneapp/kit/commit/aab6970740755a593361de192d8fcf991bf73984) by @kmendell)
* wait for removed pollers to exit before reconciling([e80cced](https://github.com/getarcaneapp/kit/commit/e80cced494255d1438fd0a8625a2e763bddfa28a) by @kmendell)
* drop hub entries when their runner exits([b1fc5c4](https://github.com/getarcaneapp/kit/commit/b1fc5c423802ab8380cb248b98cd8f313b346d1f) by @kmendell)
* inline attrs of empty-key slog groups([0c65b2c](https://github.com/getarcaneapp/kit/commit/0c65b2c74116c4636a24054b3e8242bf959bb8fb) by @kmendell)
* bump deps([a7c1bfe](https://github.com/getarcaneapp/kit/commit/a7c1bfea542b3fb145814e95a2ec01de83791002) by @kmendell)

### Performance improvements

* skip attr map allocation for attr-less log records([7a41670](https://github.com/getarcaneapp/kit/commit/7a416700989f7c1399837211e015d566972c98f1) by @kmendell)

### Other

* drop ReadAllLogs and the unused Follow log option([8753fbf](https://github.com/getarcaneapp/kit/commit/8753fbf0cbcedb051628e4c8045db1edbbbcd301) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.3.1...docker/v0.3.2

## docker/v0.3.1

### Bug fixes

* bump golang deps([7efb0f2](https://github.com/getarcaneapp/kit/commit/7efb0f2fab12e5bcddc7b82435f0df3606700d3d) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.3.0...docker/v0.3.1

## docker/v0.3.0

### New features

* add CopyToContainer and CopyFromContainer archive helpers([86294c5](https://github.com/getarcaneapp/kit/commit/86294c58b0e6bdb42c2fd90501bfa81d1da2f222) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.2.0...docker/v0.3.0

## docker/v0.2.0

### New features

* move to kit.getarcane.app/docker([76581a3](https://github.com/getarcaneapp/kit/commit/76581a3eacd15ebd1449ec3c0599ef03d2353274) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.1.4...docker/v0.2.0

## docker/v0.1.4

### Bug fixes

* realign structs([58ba675](https://github.com/getarcaneapp/kit/commit/58ba675f6a8a1b6b2eb7338a5d8ff1050620248c) by @kmendell)
* take ExecRequest and LogOptions structs([952048d](https://github.com/getarcaneapp/kit/commit/952048dc1746650df14416d014d2036f47348418) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.1.3...docker/v0.1.4

## docker/v0.1.3

### Bug fixes

* return the second log reader's error([68e8de1](https://github.com/getarcaneapp/kit/commit/68e8de1f59d130c369021ebecce7b2c9049cbb1d) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.1.2...docker/v0.1.3

## docker/v0.1.2

### Bug fixes

* convert to keyed literals and drop Internal names([f4dbf02](https://github.com/getarcaneapp/kit/commit/f4dbf0275260d6343f702e5128feddc1d3c6f0a6) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.1.1...docker/v0.1.2

## docker/v0.1.1

### Bug fixes

* bump deps across all modules([bf8bf7f](https://github.com/getarcaneapp/kit/commit/bf8bf7fb40e108ff9b3bb580b4e47b3eae85da69) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/docker/v0.1.0...docker/v0.1.1

## docker/v0.1.0

### New features

* add docker convert([f0cded7](https://github.com/getarcaneapp/kit/commit/f0cded781e43f05cfc129894e53372c6eb37d00c) by @kmendell)
* add docker module([fe017e1](https://github.com/getarcaneapp/kit/commit/fe017e1069781aa53a6a9e98bd7df13616710b15) by @kmendell)



