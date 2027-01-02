# Observability key normalization

The [diagnostic profile](https://github.com/Zubrium/cdn/actions/runs/53291550251)
reported 5.47 s cumulative in strings.(*Replacer).build out of 45.73 s CPU
samples. The hot isSensitiveKey path created a replacer for every key.
The replacement rules and sensitive-key checks remain the same.

Three 300 ms samples per key, local Apple Silicon, Go 1.26.4, GOMAXPROCS=2.
Values below are medians; this is a microbenchmark, not a product RPS result.

| Key | Before ns/op | After ns/op | Before B/op | After B/op |
| --- | ---: | ---: | ---: | ---: |
| service.name | 726.6 | 144.1 | 6752 | 16 |
| operation.id | 727.6 | 147.2 | 6752 | 16 |
| resource_class | 737.7 | 161.1 | 6752 | 16 |

Command: go test -run '^$' -bench '^BenchmarkSensitiveKeyNormalization$' -benchtime=300ms -count=3 ./observability
The before run used the previous source via a Go overlay. The concurrent
normalization test and existing package tests passed with -race; pkg go vet
and go build also passed. Product load remains a separate gate.
