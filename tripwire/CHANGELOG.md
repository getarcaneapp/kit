## tripwire/v0.2.4

### Bug fixes

* update indirect dependencies([95476be](https://github.com/getarcaneapp/kit/commit/95476be3f77b3d804c77c84680a0228b44a07f4f) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/tripwire/v0.2.3...tripwire/v0.2.4

## tripwire/v0.2.3

### Bug fixes

* use canonical absolute paths for symlink targets([6d473a4](https://github.com/getarcaneapp/kit/commit/6d473a4a315eb078b09e76ebead185ec94a87555) by @kmendell)
* handle dot and filesystem root watch paths([cf43e66](https://github.com/getarcaneapp/kit/commit/cf43e66c105fb798e7502ae0096e1249e0890951) by @kmendell)
* clamp negative durations and backoff overflow([0735f88](https://github.com/getarcaneapp/kit/commit/0735f88bcbfe74100df12c856363b1443452021d) by @kmendell)
* propagate depth-0 stat errors when following symlinks([6a1b45d](https://github.com/getarcaneapp/kit/commit/6a1b45da863818b9ee4e3cb85fbff216b0331bba) by @kmendell)
* preserve sibling symlinks and shallowest depth in walk([62c77b7](https://github.com/getarcaneapp/kit/commit/62c77b74a95ee0f4c61a32464e9e8d32e05a27a1) by @kmendell)
* attach new dirs under shallowest shared symlink([e0daf8f](https://github.com/getarcaneapp/kit/commit/e0daf8f36402e7445dfd78f565b963be5807f53c) by @kmendell)
* keep watches covered by remaining symlink aliases([933dc06](https://github.com/getarcaneapp/kit/commit/933dc06815e1fcca4f4f9198e5568727033c7c94) by @kmendell)
* release old target watches on atomic symlink replacement([770a035](https://github.com/getarcaneapp/kit/commit/770a03550c676aa8eed33ebd6b4b02c7abc0d0b6) by @kmendell)

### Performance improvements

* avoid quadratic slice inserts during tree walk([a62f138](https://github.com/getarcaneapp/kit/commit/a62f1380c079fa09a962b84a36eb8b80a80a4802) by @kmendell)
* index symlink paths to avoid full alias scans in forget([18ba60e](https://github.com/getarcaneapp/kit/commit/18ba60e49e9d8b900f3f25428eff0e2db960016b) by @kmendell)
* avoid redundant locate and allocation in logical([16264c5](https://github.com/getarcaneapp/kit/commit/16264c5bae527cdf3e4bbba011433aa30539f554) by @kmendell)
* skip dirTarget syscalls for skipped symlinks during walk([49223d3](https://github.com/getarcaneapp/kit/commit/49223d32b43a34aba73fa698c708df84224abd9d) by @kmendell)

### Other

* drop kit dependency([bc027de](https://github.com/getarcaneapp/kit/commit/bc027de611d319f2d87a30683f1b1848e7dfe2b3) by @kmendell)
* deduplicate path containment checks([e7768d2](https://github.com/getarcaneapp/kit/commit/e7768d2dfddc3c1d17af89aada70bbfa97594adb) by @kmendell)
* cover subscription reopen and external symlink cycles([358d680](https://github.com/getarcaneapp/kit/commit/358d680bee7a191257f26ed55802805960b5bae6) by @kmendell)
* log startErr in TestStopIsIdempotentAfterStart([6a7df71](https://github.com/getarcaneapp/kit/commit/6a7df71620d8ceedfcca8e172b1fb606dbaa3c0a) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/tripwire/v0.2.2...tripwire/v0.2.3

## tripwire/v0.2.2

### Other

* deduplicate symlink path resolution([2d9738b](https://github.com/getarcaneapp/kit/commit/2d9738b7be6d96a2ca31c63db163ebac01929ae7) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/tripwire/v0.2.1...tripwire/v0.2.2

## tripwire/v0.2.1

### Bug fixes

* release child watches when a directory is renamed([11f3f65](https://github.com/getarcaneapp/kit/commit/11f3f659fcf395b8d48b28e8826e5a50e46549be) by @kmendell)

### Performance improvements

* hand off batch maps instead of clearing and copying([66888f4](https://github.com/getarcaneapp/kit/commit/66888f4153a78a0ca6e60aeb06c35a49ae9b3c16) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/tripwire/v0.2.0...tripwire/v0.2.1

## tripwire/v0.2.0

### New features

* watch multiple roots with one watcher([f383e9d](https://github.com/getarcaneapp/kit/commit/f383e9db5cd7ff7d73dc4715ec2a008ce5fc1d48) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/tripwire/v0.1.2...tripwire/v0.2.0

## tripwire/v0.1.2

### Bug fixes

* bump golang deps([7efb0f2](https://github.com/getarcaneapp/kit/commit/7efb0f2fab12e5bcddc7b82435f0df3606700d3d) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/tripwire/v0.1.1...tripwire/v0.1.2

## tripwire/v0.1.1

### Bug fixes

* require kit.getarcane.app([839b08f](https://github.com/getarcaneapp/kit/commit/839b08fe409954866a8ef27d0d120fd2c1ec3b78) by @kmendell)



**Full Changelog**: https://github.com/getarcaneapp/kit/compare/tripwire/v0.1.0...tripwire/v0.1.1

## tripwire/v0.1.0

### New features

* add new tripwire module([c071701](https://github.com/getarcaneapp/kit/commit/c071701deddaaea9bdaf54958754c3c89f2b5b8e) by @kmendell)



