## builds/v0.7.3

### Bug fixes

* bump dependencies([3416fa4](https://github.com/getarcaneapp/kit/commit/3416fa4a59d303029687010d2247808cbcc75025) by @kmendell)
* skip the BuildKit session on Podman ([#40](https://github.com/getarcaneapp/kit/pull/40) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.7.2...builds/v0.7.3

## builds/v0.7.2

### Bug fixes

* bump dependencies([158c08b](https://github.com/getarcaneapp/kit/commit/158c08b8d18b9721b92179c8a6c2766009b49eec) by @kmendell)
* prefer Dockerfile-specific ignore rules in build archives([f0decec](https://github.com/getarcaneapp/kit/commit/f0decec8d79c18ee0b49ee4a01beb335af507c97) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.7.1...builds/v0.7.2

## builds/v0.7.1



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.7.0...builds/v0.7.1

## builds/v0.7.0

### New features

* expose public types and errors directly from the api package([06c6ce3](https://github.com/getarcaneapp/kit/commit/06c6ce323edf84e8ac6b06d6e1d65115b427afbd) by @kmendell)

### Bug fixes

* bump dependencies([bce06b0](https://github.com/getarcaneapp/kit/commit/bce06b095b59244a19304fcdaacd55e46d70a843) by @kmendell)

### Other

* switch test assertions to go-openapi/testify v2([c1abb0a](https://github.com/getarcaneapp/kit/commit/c1abb0aecc5f21a10e08cf8bcaafc91dc21f9c4a) by @kmendell)
* standardize import aliases([4eaa661](https://github.com/getarcaneapp/kit/commit/4eaa661a3d7a7fde8530366657db469421b70609) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.6.5...builds/v0.7.0

## builds/v0.6.5

### Bug fixes

* prefer BuildKit sessions for local builds([85cb768](https://github.com/getarcaneapp/kit/commit/85cb768061c443a94386a03865eb165d5b7b2d77) by @Kyle Mendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.6.4...builds/v0.6.5

## builds/v0.6.4

### Bug fixes

* bump dependencies([63cde22](https://github.com/getarcaneapp/kit/commit/63cde221d741d8c909e4999e7ab2cc435d52b643) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.6.3...builds/v0.6.4

## builds/v0.6.3

### Bug fixes

* update buildkit to 0.35.2, docker/cli to 29.10.2 and moby api/client([401d04b](https://github.com/getarcaneapp/kit/commit/401d04b0a9908d836d8d5861640c86a54ac18c84) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.6.2...builds/v0.6.3

## builds/v0.6.2

### Bug fixes

* drain solve status channel after cancellation([095b83d](https://github.com/getarcaneapp/kit/commit/095b83df5d210a5b6243d9e629dba7c7d9b8c6b6) by @kmendell)
* wait for progress stream before returning on solve error([c1cc4db](https://github.com/getarcaneapp/kit/commit/c1cc4dbeb88fae3408a1548d0ad867c10b1ab83f) by @kmendell)
* ignore canceled session dial error after docker build finishes([30c0ec6](https://github.com/getarcaneapp/kit/commit/30c0ec63500fde704a1f9c533b3eaff55e8e7108) by @kmendell)
* forward network, hosts, shm, and ulimits to BuildKit sessions([17994ed](https://github.com/getarcaneapp/kit/commit/17994ededc5092705734abf80f4e89a308430391) by @kmendell)
* avoid re-applying .dockerignore to staged build context([2289dc6](https://github.com/getarcaneapp/kit/commit/2289dc6ce5fe19e9465d9b90e020c07efa9c2423) by @kmendell)
* start ImageLoad lazily in BuildKit docker exporter([61629e7](https://github.com/getarcaneapp/kit/commit/61629e752d0a9226658d1a31c3b043e1ba324f6d) by @kmendell)
* avoid Depot double-close and finish canceled builds cleanly([989f667](https://github.com/getarcaneapp/kit/commit/989f6675aafc2d52f0b52a1304bd27cc189b1b76) by @kmendell)
* create parent dirs before staging re-included symlinks([a878b2c](https://github.com/getarcaneapp/kit/commit/a878b2c572d8fbaa38e638bc2368229c0b88d99f) by @kmendell)
* reject backslash traversal in git build context subdir([11d9bf4](https://github.com/getarcaneapp/kit/commit/11d9bf4637b0bb53c6686cc271f51cb664996386) by @kmendell)
* capture image digest from Docker build stream([c8905a0](https://github.com/getarcaneapp/kit/commit/c8905a031becd11058e238e8c134bd871bbb850c) by @kmendell)
* fall back to docker config on push and normalize auth map keys([015cd51](https://github.com/getarcaneapp/kit/commit/015cd51c453c09967bb8d8f74e00dbe9cca7d2a1) by @kmendell)
* trim context dir and validate context/Dockerfile path types([3d95e31](https://github.com/getarcaneapp/kit/commit/3d95e31e980edaa2472ecfddd152d45b45334a89) by @kmendell)

### Performance improvements

* load registry auth configs once per build([0e92f91](https://github.com/getarcaneapp/kit/commit/0e92f913743decfe9ed9d3595a1ca67be5cd3120) by @kmendell)
* stream staged Dockerfile into tar instead of copying context to disk([e39e1f1](https://github.com/getarcaneapp/kit/commit/e39e1f1039d76f9664d6ad8306f386a48f2472d3) by @kmendell)
* resolve build filesystem input and .dockerignore once per build([3b5b8eb](https://github.com/getarcaneapp/kit/commit/3b5b8ebb9f33050c1ff2ca73de214ca13a7ddaa8) by @kmendell)
* avoid per-instruction map allocation when inspecting Dockerfiles([99d29d9](https://github.com/getarcaneapp/kit/commit/99d29d9ccf92dcc5453cbdeca187704cf342d235) by @kmendell)

### Other

* add unit tests for progress stream rendering and contextsource([0483e61](https://github.com/getarcaneapp/kit/commit/0483e612b26493f110387ff7d923981801eb9f23) by @kmendell)
* remove single-implementation buildProvider and dead code([6feb6ba](https://github.com/getarcaneapp/kit/commit/6feb6ba3fa56694716f0df10100d5576c5ceea98) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.6.1...builds/v0.6.2

## builds/v0.6.1

### Bug fixes

* bump deps([7b9c5d3](https://github.com/getarcaneapp/kit/commit/7b9c5d3a880cd278cbac4a96e08ac3fbff623e62) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.6.0...builds/v0.6.1

## builds/v0.6.0

### New features

* add kit.getarcane.app/semver and migrate updater off Masterminds/semver([78c5df3](https://github.com/getarcaneapp/kit/commit/78c5df3c7dd267e04e78b5fd2fcd5800c81c7da0) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.5.6...builds/v0.6.0

## builds/v0.5.6

### Bug fixes

* bump deps([402d3a1](https://github.com/getarcaneapp/kit/commit/402d3a139ec3a783447f54a294e3c561109df625) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.5.5...builds/v0.5.6

## builds/v0.5.5

### Bug fixes

* bump deps([226381c](https://github.com/getarcaneapp/kit/commit/226381c10651f3c26a13a47bcf9583aebf4aac5d) by @kmendell)

### Other

* remove duplicate builder and jsonstream helpers and inject logger([cb12b62](https://github.com/getarcaneapp/kit/commit/cb12b62fa7b0406e3847b002fadf88b2210c01bc) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.5.4...builds/v0.5.5

## builds/v0.5.4

### Bug fixes

* bump docker/moby deps([74c7bbe](https://github.com/getarcaneapp/kit/commit/74c7bbeea90555426f17a59976d6e0ae174ccaed) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.5.3...builds/v0.5.4

## builds/v0.5.3

### Bug fixes

* skip non-regular files when staging the build context([7aa5d05](https://github.com/getarcaneapp/kit/commit/7aa5d05941a01bd4f7d8daf58d4b7bb7048645a8) by @kmendell)
* stop copying ignored context files for staged dockerfiles([e85f62a](https://github.com/getarcaneapp/kit/commit/e85f62aaa7c0d23b0f4b1cd75a0b794123276c0a) by @kmendell)
* stage read-only context directories([d4922b3](https://github.com/getarcaneapp/kit/commit/d4922b32f600fb71597497ac9bad821464d4ce4c) by @kmendell)
* drop blank platforms once before building([e480af0](https://github.com/getarcaneapp/kit/commit/e480af06833a7128eff48c149e96beb07b34f7b7) by @kmendell)
* reject git context refs that start with a dash([8e402c0](https://github.com/getarcaneapp/kit/commit/8e402c0cef5673c087f8136b119419614b765abb) by @kmendell)
* resolve lint issues in context staging and tests([269ee9b](https://github.com/getarcaneapp/kit/commit/269ee9be792c0846f361df2e5a04dc6a9cbda412) by @kmendell)
* bump deps([a7c1bfe](https://github.com/getarcaneapp/kit/commit/a7c1bfea542b3fb145814e95a2ec01de83791002) by @kmendell)

### Performance improvements

* load registry auth once per push([b3f4c22](https://github.com/getarcaneapp/kit/commit/b3f4c2206628bf54fd9d27733f37477933408b5c) by @kmendell)

### Documentation

* drop git url from the context dir description([be34b32](https://github.com/getarcaneapp/kit/commit/be34b3218cb64418b1c5028fc6915910262ddbee) by @kmendell)

### Other

* type the build provider map([e2d9fa9](https://github.com/getarcaneapp/kit/commit/e2d9fa97d5219e323eb4d637e25a302bf18c8dfc) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.5.2...builds/v0.5.3

## builds/v0.5.2

### Bug fixes

* bump golang deps([7efb0f2](https://github.com/getarcaneapp/kit/commit/7efb0f2fab12e5bcddc7b82435f0df3606700d3d) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.5.1...builds/v0.5.2

## builds/v0.5.1

### Bug fixes

* bump depot-go, docker cli, buildkit and fsutil([9c86eaf](https://github.com/getarcaneapp/kit/commit/9c86eaf3cbc3d931a10835e039bcf2ed8440333d) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.5.0...builds/v0.5.1

## builds/v0.5.0

### New features

* move to kit.getarcane.app/builds([bdd0da4](https://github.com/getarcaneapp/kit/commit/bdd0da41247b5a069c33056e06f908397209daa3) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.4.9...builds/v0.5.0

## builds/v0.4.9

### Bug fixes

* realign structs([58ba675](https://github.com/getarcaneapp/kit/commit/58ba675f6a8a1b6b2eb7338a5d8ff1050620248c) by @kmendell)
* validate required providers once in NewService([a4e6016](https://github.com/getarcaneapp/kit/commit/a4e60160d37fa2b0405338278627b6d5ba9fc92a) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.4.8...builds/v0.4.9

## builds/v0.4.8



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.4.7...builds/v0.4.8

## builds/v0.4.7

### Bug fixes

* return the progress display error from docker build streams([2ca4bf2](https://github.com/getarcaneapp/kit/commit/2ca4bf2f8376fbe93a6ec5b625f0c25a902bdd3a) by @kmendell)
* bump deps([b1c02ac](https://github.com/getarcaneapp/kit/commit/b1c02ac9e1bb12b26121768b16e9d5b651cc0ff0) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.4.6...builds/v0.4.7

## builds/v0.4.6

### Bug fixes

* convert to keyed literals and inline helpers([b34a3a0](https://github.com/getarcaneapp/kit/commit/b34a3a0d860fbb6a1e405acaa5a14ec410690b33) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.4.5...builds/v0.4.6

## builds/v0.4.5

### Bug fixes

* bump deps across all modules([bf8bf7f](https://github.com/getarcaneapp/kit/commit/bf8bf7fb40e108ff9b3bb580b4e47b3eae85da69) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.4.4...builds/v0.4.5

## builds/v0.4.4

### Bug fixes

* cleanup un-needed functions([0219021](https://github.com/getarcaneapp/kit/commit/021902153905003018894bc13b4cfa47491d4ec7) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.4.3...builds/v0.4.4

## builds/v0.4.3

### New features

* move over helpers from arcane codebase([b4272a8](https://github.com/getarcaneapp/kit/commit/b4272a870d13199eda8d13493ac86b1ad657b7f5) by @kmendell)

### Bug fixes

* update deps([03fe0c8](https://github.com/getarcaneapp/kit/commit/03fe0c8e1d6670abead50f9efd8628e9cb67592c) by @kmendell)

### Dependencies

* bump github.com/docker/cli from 29.8.1+incompatible to 29.8.2+incompatible ([#15](https://github.com/getarcaneapp/kit/pull/15) by @dependabot[bot])



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.4.2...builds/v0.4.3

## builds/v0.4.2

### Bug fixes

* parse Dockerfiles, .dockerignore and build options with upstream libraries([2bd3f78](https://github.com/getarcaneapp/kit/commit/2bd3f789786118c772e222cd8f041aa1c3dae775) by @kmendell)

### Dependencies

* bump golang.org/x/text from 0.41.0 to 0.42.0 ([#6](https://github.com/getarcaneapp/kit/pull/6) by @dependabot[bot])
* bump github.com/containerd/containerd/v2 from 2.3.4 to 2.3.5 in /builds ([#4](https://github.com/getarcaneapp/kit/pull/4) by @dependabot[bot])
* bump github.com/docker/cli from 29.8.0+incompatible to 29.8.1+incompatible ([#8](https://github.com/getarcaneapp/kit/pull/8) by @dependabot[bot])
* bump github.com/containerd/containerd/v2 from 2.3.5 to 2.3.6 ([#14](https://github.com/getarcaneapp/kit/pull/14) by @dependabot[bot])



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.4.1...builds/v0.4.2

## builds/v0.4.1

### Bug fixes

* bump deps([652777f](https://github.com/getarcaneapp/kit/commit/652777f47422cf07e595f5169e8479e63ce7d5bd) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/builds/v0.4.0...builds/v0.4.1

