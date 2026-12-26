## updater/v0.15.3

### Bug fixes

* bump dependencies([487641c](https://github.com/getarcaneapp/kit/commit/487641c9b7e94e71a1861acac8e176572caa5eb9) by @kmendell)
* keep containers running when their original network is gone ([#41](https://github.com/getarcaneapp/kit/pull/41) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.15.2...updater/v0.15.3

## updater/v0.15.2

### Bug fixes

* bump dependencies([7ec8319](https://github.com/getarcaneapp/kit/commit/7ec8319a4bccafc8b28f245750374dd3dfc2f051) by @kmendell)
* refuse destructive auto-remove volume recreation([6c788e3](https://github.com/getarcaneapp/kit/commit/6c788e34fdc63100f81249e94f3e3bd008d86bd6) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.15.1...updater/v0.15.2

## updater/v0.15.1



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.15.0...updater/v0.15.1

## updater/v0.15.0

### New features

* expose public types directly from the root package([75c4b56](https://github.com/getarcaneapp/kit/commit/75c4b56507a09d78192d10e456c9b76df81a39c1) by @kmendell)

### Bug fixes

* bump dependencies([504703b](https://github.com/getarcaneapp/kit/commit/504703bfc7389bcc50e0d41b115ec889cee715b7) by @kmendell)

### Other

* standardize import aliases([5f9d749](https://github.com/getarcaneapp/kit/commit/5f9d749d1a7137aeee54b6d00ad7365643ef4833) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.14.7...updater/v0.15.0

## updater/v0.14.7

### Bug fixes

* bump dependencies([900969a](https://github.com/getarcaneapp/kit/commit/900969a37afb6c2d228c90614fb76e23519d8867) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.14.6...updater/v0.14.7

## updater/v0.14.6

### Bug fixes

* accept partial version tags with tag policies ([#35](https://github.com/getarcaneapp/kit/pull/35) by @Mczubi)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.14.5...updater/v0.14.6

## updater/v0.14.5

### Bug fixes

* update docker/cli to 29.10.2 and moby api/client([34e8720](https://github.com/getarcaneapp/kit/commit/34e8720364838abb13a17fd1d66793bdfa6ae2a3) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.14.4...updater/v0.14.5

## updater/v0.14.4

### Bug fixes

* inspect and lock containers before building Compose batches([550031d](https://github.com/getarcaneapp/kit/commit/550031dd17842f6cf05483b7d28b9ce6d504451c) by @kmendell)
* still restart stale containers when pending image was pre-pulled([c7112f1](https://github.com/getarcaneapp/kit/commit/c7112f1995fa2285b33ca829b96acdf11e222041) by @kmendell)
* verify mixed Compose groups per service instead of per project([8390c5e](https://github.com/getarcaneapp/kit/commit/8390c5ec3a41b5e8e6dc88ed047a6cbc142d5697) by @kmendell)
* keep clearing applied targeted records after a clear error([68624bd](https://github.com/getarcaneapp/kit/commit/68624bde2f1bb2d3c533ceba038dfaa349917c0b) by @kmendell)
* keep shared unscoped pending records while sibling containers lag([66e0289](https://github.com/getarcaneapp/kit/commit/66e028964912229cc46b3e947fc7a196374307bd) by @kmendell)
* skip empty refs and canceled contexts in GetImageIDsForRef fallback([b963953](https://github.com/getarcaneapp/kit/commit/b9639535c78a77d71d721bc1d90581cccee3a60d) by @kmendell)
* skip the Docker socket proxy container in UpdateContainer([fc5380f](https://github.com/getarcaneapp/kit/commit/fc5380f81c4ee43f41fa55b6ddf1fce53765729d) by @kmendell)
* align CheckContainerUpdate lookup and pullable ref resolution with UpdateContainer([adaaf68](https://github.com/getarcaneapp/kit/commit/adaaf68812c0d42b6d7cc03935b46a3d71861ae0) by @kmendell)
* record single-container UpdateContainer results with RunRecorder([076e547](https://github.com/getarcaneapp/kit/commit/076e54761a34d65e2ad8c4b4b9b6de5d1a4812ba) by @kmendell)
* return ErrNilDockerClient consistently and drop dead error sentinels([6b3fa73](https://github.com/getarcaneapp/kit/commit/6b3fa736ad210a4955cf6c6ba99703b5a829fba2) by @kmendell)
* prefer running Compose metadata container and use flag-safe CLI args([a67739e](https://github.com/getarcaneapp/kit/commit/a67739eb422a0bf61a6ce0f7fa6a0ea315ed4199) by @kmendell)
* include image ref in MemoryPendingStore keys to prevent tag collisions([222a9b4](https://github.com/getarcaneapp/kit/commit/222a9b4e5cad8afca87eac10c68d0c9822da92a0) by @kmendell)
* strip leading slashes from container network and depends-on names([19448ca](https://github.com/getarcaneapp/kit/commit/19448ca2e7db2ada286590ebdd0b7a465cb9fb85) by @kmendell)
* match tag-policy, configured-image, and depends-on labels case-insensitively([40976b5](https://github.com/getarcaneapp/kit/commit/40976b50b214cc352b0d5174af5ad58fedfbaa7a) by @kmendell)
* bound single-container Compose lookup and verification with OperationTimeout([06ce831](https://github.com/getarcaneapp/kit/commit/06ce83147d4c2874be3bd59221b94b83f6f4955f) by @kmendell)

### Performance improvements

* filter ineligible implicit candidates before Docker inspect([6c07c01](https://github.com/getarcaneapp/kit/commit/6c07c0113ae2e935755b5a90992b30afef7c7e11) by @kmendell)
* coalesce repeated DockerClient health pings within a short window([41b338f](https://github.com/getarcaneapp/kit/commit/41b338f47d1d7dc4567d9cdbc6e4b73358b25df5) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.14.3...updater/v0.14.4

## updater/v0.14.3

### Bug fixes

* do not roll back standalone recreate on event record error([519486c](https://github.com/getarcaneapp/kit/commit/519486cc245a797a8e7cc06e26b9ed41de2fb22e) by @kmendell)
* honor SelfContainerID in compose groups, rankings, and swarm checks([1125b51](https://github.com/getarcaneapp/kit/commit/1125b51a1ccd034b80e22e7d53dff11189cc1140) by @kmendell)
* inspect container directly in UpdateContainer instead of substring filter([848e10b](https://github.com/getarcaneapp/kit/commit/848e10be6df2f89d94e57cf3efdb8d8eb4907fe3) by @kmendell)
* recreate unchanged images when ApplyPending runs with Force([03ded8b](https://github.com/getarcaneapp/kit/commit/03ded8b32d023f8d16ff5a00738a7b4d3450aa14) by @kmendell)
* detach backup rename and restore stopped container on rename failure([420f637](https://github.com/getarcaneapp/kit/commit/420f63739760660f9abf699b681dac1dbfad0818) by @kmendell)
* keep pending records after inspect failure or busy-container skip([0ec6db1](https://github.com/getarcaneapp/kit/commit/0ec6db1a8a9f761f51a5b433ca8a425466e099de) by @kmendell)
* keep cached Docker client when caller context is canceled([3868fae](https://github.com/getarcaneapp/kit/commit/3868fae1a14d122fa5ba0068750c1513061ec904) by @kmendell)
* normalize remote digest in CheckImageNeedsUpdate([109d755](https://github.com/getarcaneapp/kit/commit/109d755ad04417752774f5de83a60586c4220a7e) by @kmendell)
* refcount active project updates and guard release callbacks with sync.Once([49e78b9](https://github.com/getarcaneapp/kit/commit/49e78b9b014f4d9a95ba16de3cd87ff20661266f) by @kmendell)
* bound detached operations with OperationTimeout or fallback deadline([462bc42](https://github.com/getarcaneapp/kit/commit/462bc429b4ebe8d082c7a92f878ae0964829759d) by @kmendell)
* guard nil Docker client in default puller and compose updater([36ccdf1](https://github.com/getarcaneapp/kit/commit/36ccdf1ffc96848e0a8c9fb49b93ba9577093f0f) by @kmendell)
* only fall back from HEAD to GET when digest header is missing([c405766](https://github.com/getarcaneapp/kit/commit/c405766379a1308b5ead1df96e8cdd5f1ad6e5e1) by @kmendell)
* ignore inactive pending records when choosing targeted apply path([6d71ece](https://github.com/getarcaneapp/kit/commit/6d71ece760bcab321783a0895051310b86438c5b) by @kmendell)

### Performance improvements

* compile tag policy once and rank candidates before filtering([fe8695f](https://github.com/getarcaneapp/kit/commit/fe8695fb21385edec4357460e4b26958ee3541c1) by @kmendell)
* cache Compose project lookups within a run([e764565](https://github.com/getarcaneapp/kit/commit/e764565d5565b30f3333ba9affca76b64d2ad846) by @kmendell)
* avoid normalizing container image refs per targeted record([0a30a39](https://github.com/getarcaneapp/kit/commit/0a30a3948a1298576c0c43f33526bda51bed0f1e) by @kmendell)
* skip marshaling pull progress when discarding output([5be7264](https://github.com/getarcaneapp/kit/commit/5be72643a74c39a025a26c02dadc6742a7146e0f) by @kmendell)
* check exact label key before case-insensitive scan([d80721b](https://github.com/getarcaneapp/kit/commit/d80721b09956f61c9f3b7f7988689a8ae14449fa) by @kmendell)

### Other

* unify eligibility checks, compose verification, and immutability helper([523dc84](https://github.com/getarcaneapp/kit/commit/523dc843937fb55578443e199333ebb1272ce604) by @kmendell)
* remove unused ContainerWithDeps.Inspect and dead restart error return([8c42fec](https://github.com/getarcaneapp/kit/commit/8c42fec17ee60e5d1f337199b8f72874615cb053) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.14.2...updater/v0.14.3

## updater/v0.14.2

### Bug fixes

* report no limit when a registry sends no rate-limit headers([c2b1c9e](https://github.com/getarcaneapp/kit/commit/c2b1c9ec57e5da190996215ef9d2895ef2ca280e) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.14.1...updater/v0.14.2

## updater/v0.14.1

### Bug fixes

* keep a container when the post-pull comparison fails ([#33](https://github.com/getarcaneapp/kit/pull/33) by @neurekadev)
* update update types([71c8b2b](https://github.com/getarcaneapp/kit/commit/71c8b2bf63f67c55ee554d78e4731f0df54229d0) by @kmendell)
* bump deps([7b9c5d3](https://github.com/getarcaneapp/kit/commit/7b9c5d3a880cd278cbac4a96e08ac3fbff623e62) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.14.0...updater/v0.14.1

## updater/v0.14.0

### New features

* add TagCandidateFilter to skip unusable tag candidates([e1d20e3](https://github.com/getarcaneapp/kit/commit/e1d20e3759b8ec43c206d383ad70cb81472639da) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.13.0...updater/v0.14.0

## updater/v0.13.0

### New features

* add kit.getarcane.app/semver and migrate updater off Masterminds/semver([78c5df3](https://github.com/getarcaneapp/kit/commit/78c5df3c7dd267e04e78b5fd2fcd5800c81c7da0) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.12.6...updater/v0.13.0

## updater/v0.12.6

### Bug fixes

* bump deps([402d3a1](https://github.com/getarcaneapp/kit/commit/402d3a139ec3a783447f54a294e3c561109df625) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.12.5...updater/v0.12.6

## updater/v0.12.5

### Bug fixes

* bump deps([226381c](https://github.com/getarcaneapp/kit/commit/226381c10651f3c26a13a47bcf9583aebf4aac5d) by @kmendell)

### Other

* deduplicate registry, compose, and result helpers and inject logger([58be8d7](https://github.com/getarcaneapp/kit/commit/58be8d79fba283e07540284403cf35efb30c077a) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.12.4...updater/v0.12.5

## updater/v0.12.4

### Bug fixes

* bump docker/moby deps([74c7bbe](https://github.com/getarcaneapp/kit/commit/74c7bbeea90555426f17a59976d6e0ae174ccaed) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.12.3...updater/v0.12.4

## updater/v0.12.3

### Bug fixes

* fail pulls on daemon-reported stream errors([54a7db4](https://github.com/getarcaneapp/kit/commit/54a7db4c46ec672e8b3b7db48a7d057ad3a97eba) by @kmendell)
* finish recreate and rollback after caller cancel([ea04fd3](https://github.com/getarcaneapp/kit/commit/ea04fd33b08b7ec7efdcf773587596d15572d645) by @kmendell)
* report implicit compose restarts as restarted([0014367](https://github.com/getarcaneapp/kit/commit/001436716f574d7307f4d025f70f10f77342e56a) by @kmendell)
* skip containers another update already holds([00abe70](https://github.com/getarcaneapp/kit/commit/00abe705658ed117a8138f7f63b0b5c507fdada9) by @kmendell)
* verify compose services after a digest update([b2bf6f2](https://github.com/getarcaneapp/kit/commit/b2bf6f2cdd65db079a8249b23245d63c45a5d03c) by @kmendell)
* end compose flags before label-sourced service names([bce92ce](https://github.com/getarcaneapp/kit/commit/bce92ce24f0deafd65b7731d00540d1685e44beb) by @kmendell)
* resolve lint issues from the review fixes([39802c8](https://github.com/getarcaneapp/kit/commit/39802c8212bb20384db274e08788a4e3b26e1faf) by @kmendell)
* keep the configured image ref when rolling back from an image id([eb143ee](https://github.com/getarcaneapp/kit/commit/eb143ee3da9eaa723d5c8dfba2308c9562ea5f23) by @kmendell)
* bump deps([a7c1bfe](https://github.com/getarcaneapp/kit/commit/a7c1bfea542b3fb145814e95a2ec01de83791002) by @kmendell)

### Performance improvements

* inspect and load exclusions once per targeted run([ef6390a](https://github.com/getarcaneapp/kit/commit/ef6390af1fd5df091505da3e89d578ab3149537b) by @kmendell)

### Other

* drop redundant nil check before PreserveConfiguredRef([47310dc](https://github.com/getarcaneapp/kit/commit/47310dcbbdb6823130b5b9f3908de0a58ca85f5f) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.12.2...updater/v0.12.3

## updater/v0.12.2

### Bug fixes

* tidy go.mod([721d71f](https://github.com/getarcaneapp/kit/commit/721d71f023ceaf62c9d37e364d34336da85ab9c5) by @kmendell)
* bump golang deps([7efb0f2](https://github.com/getarcaneapp/kit/commit/7efb0f2fab12e5bcddc7b82435f0df3606700d3d) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.12.1...updater/v0.12.2

## updater/v0.12.1

### Bug fixes

* bump kit to v0.6.0 and merge replace directives([5213156](https://github.com/getarcaneapp/kit/commit/5213156aca57ca1fb76ed97b28d83751f406c0aa) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.12.0...updater/v0.12.1

## updater/v0.12.0

### New features

* move to kit.getarcane.app/updater([3c904f8](https://github.com/getarcaneapp/kit/commit/3c904f8f4140e4a8d224675bbd35053b07106363) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.11.14...updater/v0.12.0

## updater/v0.11.14

### Bug fixes

* realign structs([58ba675](https://github.com/getarcaneapp/kit/commit/58ba675f6a8a1b6b2eb7338a5d8ff1050620248c) by @kmendell)
* take request structs and build Config in one literal([30e97cb](https://github.com/getarcaneapp/kit/commit/30e97cbbcee5ca4140b07cf56385641ed000d3b0) by @kmendell)
* use CreateRequest; align exclusion test with batch opt-out bypass([a0edbaa](https://github.com/getarcaneapp/kit/commit/a0edbaa2fbd6ded5ba904a2da182ca2f7d5bc9a7) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.11.13...updater/v0.11.14

## updater/v0.11.13

### Bug fixes

* let user-requested batch runs skip opt-outs; add unmanaged guard([428fe53](https://github.com/getarcaneapp/kit/commit/428fe53c3aea2679218fe7ecb694c8ac2800967d) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.11.12...updater/v0.11.13

## updater/v0.11.12

### Bug fixes

* bump deps([b1c02ac](https://github.com/getarcaneapp/kit/commit/b1c02ac9e1bb12b26121768b16e9d5b651cc0ff0) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.11.11...updater/v0.11.12

## updater/v0.11.11

### Bug fixes

* pass the container id when preparing the recreate host config([395894f](https://github.com/getarcaneapp/kit/commit/395894ff3461bc635f7ce6bc5ae32f035dc1e830) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.11.10...updater/v0.11.11

## updater/v0.11.10

### Bug fixes

* keep the original container until its replacement starts([167193d](https://github.com/getarcaneapp/kit/commit/167193d1f8a4dfcf87027c6f701a6f714c83f6e5) by @Kyle Mendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.11.9...updater/v0.11.10

## updater/v0.11.9

### Bug fixes

* pull and recreate targeted updates one dependency unit at a time([442d4fa](https://github.com/getarcaneapp/kit/commit/442d4fa209affd4dbb76b32fce4535f3c553030a) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.11.8...updater/v0.11.9

## updater/v0.11.8

### Bug fixes

* build results and plans with keyed literals([c2de58b](https://github.com/getarcaneapp/kit/commit/c2de58b55de32a916d3c90217a41ac24b03700d3) by @kmendell)
* rename label policy merge test after inlining([508fc1d](https://github.com/getarcaneapp/kit/commit/508fc1d4adf78c0412855d3dae79bf1e4022dc9b) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.11.7...updater/v0.11.8

## updater/v0.11.7

### Bug fixes

* bump deps across all modules([bf8bf7f](https://github.com/getarcaneapp/kit/commit/bf8bf7fb40e108ff9b3bb580b4e47b3eae85da69) by @kmendell)
* let manual container updates bypass the updater opt-out label([d63b704](https://github.com/getarcaneapp/kit/commit/d63b7043b010c4a0e0537b34d87d1a2fb0c4ac18) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.11.6...updater/v0.11.7

## updater/v0.11.6

### Bug fixes

* recreate containers per docker and compose spec ([#18](https://github.com/getarcaneapp/kit/pull/18) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.11.5...updater/v0.11.6

## updater/v0.11.5

### Bug fixes

* preserve configured image reference when recreating containers([afa3d1b](https://github.com/getarcaneapp/kit/commit/afa3d1b7ac2927cc6b816f7afee0405b1fa7359a) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.11.4...updater/v0.11.5

## updater/v0.11.4

### Bug fixes

* extend self updated type with PullImageRef([e448adc](https://github.com/getarcaneapp/kit/commit/e448adc15d80402f79e7d4b2f83e52f08773ce27) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.11.3...updater/v0.11.4

## updater/v0.11.3

### Bug fixes

* cleanup un-needed functions([0219021](https://github.com/getarcaneapp/kit/commit/021902153905003018894bc13b4cfa47491d4ec7) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.11.2...updater/v0.11.3

## updater/v0.11.2

### Bug fixes

* include arcane agent containers in self lookup([3e4e23f](https://github.com/getarcaneapp/kit/commit/3e4e23f2e98d6a4bba5adb9593cc0dc6fc052dd8) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.11.1...updater/v0.11.2

## updater/v0.11.1

### New features

* move over helpers from arcane codebase([b4272a8](https://github.com/getarcaneapp/kit/commit/b4272a870d13199eda8d13493ac86b1ad657b7f5) by @kmendell)

### Bug fixes

* update deps([03fe0c8](https://github.com/getarcaneapp/kit/commit/03fe0c8e1d6670abead50f9efd8628e9cb67592c) by @kmendell)

### Dependencies

* bump github.com/docker/cli from 29.8.1+incompatible to 29.8.2+incompatible ([#15](https://github.com/getarcaneapp/kit/pull/15) by @dependabot[bot])



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.11.0...updater/v0.11.1

## updater/v0.11.0

### Bug fixes

* take authn credentials and compare API versions with moby's package([dde730c](https://github.com/getarcaneapp/kit/commit/dde730cae1a8a737fedbf1910926983db8d9c1f7) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.10.2...updater/v0.11.0

## updater/v0.10.2

### Bug fixes

* request the scope from the registry's auth challenge ([#12](https://github.com/getarcaneapp/kit/pull/12) by @DominikZublasing)
* follow anonymous redirects when listing registry tags ([#11](https://github.com/getarcaneapp/kit/pull/11) by @GiulioSavini)

### Dependencies

* bump github.com/docker/cli from 29.8.0+incompatible to 29.8.1+incompatible ([#8](https://github.com/getarcaneapp/kit/pull/8) by @dependabot[bot])



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.10.1...updater/v0.10.2

## updater/v0.10.1

### Bug fixes

* default an undeclared strategy to digest([778f170](https://github.com/getarcaneapp/kit/commit/778f17098e1fcad9789065f14722226142eb3aa7) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.10.0...updater/v0.10.1

## updater/v0.10.0

### New features

* let UpdateContainer override settings exclusions([91b26fc](https://github.com/getarcaneapp/kit/commit/91b26fc3698916464c9a851f1b2d43056e55f44c) by @kmendell)

### Dependencies

* bump golang.org/x/text from 0.41.0 to 0.42.0 ([#6](https://github.com/getarcaneapp/kit/pull/6) by @dependabot[bot])
* bump github.com/Masterminds/semver/v3 from 3.4.0 to 3.5.0 ([#2](https://github.com/getarcaneapp/kit/pull/2) by @dependabot[bot])



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.9.3...updater/v0.10.0

## updater/v0.9.3

### Bug fixes

* apply pagination to tag based updates([7ce921b](https://github.com/getarcaneapp/kit/commit/7ce921bf97d933e51f763ea5ee35f5ad97c7dae2) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.9.2...updater/v0.9.3

## updater/v0.9.2

### Bug fixes

* apply pre-pulled updates and skip ineligible targets([95753a1](https://github.com/getarcaneapp/kit/commit/95753a1fe06394fd09086d2dc44f59abfe3efab4) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.9.1...updater/v0.9.2

## updater/v0.9.1

### Bug fixes

* auto detect tag updates([b4b62ba](https://github.com/getarcaneapp/kit/commit/b4b62baab863f4e2340dc4b84f37b2da9b41ba67) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.9.0...updater/v0.9.1

## updater/v0.9.0

### New features

* add normalization package([33cc521](https://github.com/getarcaneapp/kit/commit/33cc521755b5df62585e6a0f45561f031fde315d) by @kmendell)
* add tag based updates ([#1](https://github.com/getarcaneapp/kit/pull/1) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.8.1...updater/v0.9.0

## updater/v0.8.1

### Bug fixes

* bump deps([652777f](https://github.com/getarcaneapp/kit/commit/652777f47422cf07e595f5169e8479e63ce7d5bd) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/updater/v0.8.0...updater/v0.8.1

