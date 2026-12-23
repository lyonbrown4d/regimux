module github.com/lyonbrown4d/regimux

go 1.27.3

require (
	github.com/Masterminds/semver/v3 v3.5.0
	github.com/agext/levenshtein v1.2.3
	github.com/arcgolabs/authx v0.3.3
	github.com/arcgolabs/authx/http/fiber v0.4.1
	github.com/arcgolabs/authx/jwt v0.3.1
	github.com/arcgolabs/clientx v0.1.5
	github.com/arcgolabs/collectionx/bitset v1.0.1
	github.com/arcgolabs/collectionx/interval v1.0.1
	github.com/arcgolabs/collectionx/list v1.0.1
	github.com/arcgolabs/collectionx/mapping v1.0.1
	github.com/arcgolabs/collectionx/prefix v1.0.1
	github.com/arcgolabs/collectionx/set v1.0.1
	github.com/arcgolabs/configx v0.6.4
	github.com/arcgolabs/configx/format/hcl v0.6.2
	github.com/arcgolabs/dbx v0.1.13
	github.com/arcgolabs/dbx/migrate v0.1.7
	github.com/arcgolabs/dix v0.11.2
	github.com/arcgolabs/eventx v0.1.3
	github.com/arcgolabs/httpx v0.1.9
	github.com/arcgolabs/httpx/adapter/fiber v0.1.9
	github.com/arcgolabs/httpx/adapter/std v0.1.9
	github.com/arcgolabs/kvx v0.3.2
	github.com/arcgolabs/kvx/adapter/redis v0.2.3
	github.com/arcgolabs/kvx/adapter/valkey v0.2.3
	github.com/arcgolabs/logx v0.1.4
	github.com/arcgolabs/mapper v0.2.3
	github.com/arcgolabs/observabilityx v0.4.2
	github.com/aws/aws-sdk-go-v2 v1.51.2
	github.com/aws/aws-sdk-go-v2/config v1.34.3
	github.com/aws/aws-sdk-go-v2/credentials v1.22.3
	github.com/aws/aws-sdk-go-v2/service/s3 v1.119.3
	github.com/aws/smithy-go v1.32.0
	github.com/containerd/platforms v0.2.1
	github.com/danielgtaylor/huma/v2 v2.41.0
	github.com/distribution/reference v0.6.0
	github.com/djherbis/stream v1.5.2
	github.com/dustin/go-humanize v1.1.0
	github.com/go-co-op/gocron-redis-lock/v2 v2.2.1
	github.com/go-co-op/gocron/v2 v2.23.2
	github.com/go-playground/validator/v10 v10.30.6
	github.com/go-sql-driver/mysql v1.11.0
	github.com/gofiber/fiber/v3 v3.8.0
	github.com/gofiber/template/html/v3 v3.1.2
	github.com/gofrs/flock v0.13.2
	github.com/golang-jwt/jwt/v5 v5.4.0
	github.com/google/uuid v1.6.0
	github.com/hashicorp/golang-lru/v2 v2.0.7
	github.com/lib/pq v1.12.3
	github.com/magiconair/properties v1.8.10
	github.com/moby/moby/api v1.57.1
	github.com/moby/moby/client v0.6.4
	github.com/opencontainers/go-digest v1.0.0
	github.com/opencontainers/image-spec v1.1.1
	github.com/panjf2000/ants/v2 v2.12.1
	github.com/pressly/goose/v3 v3.30.2
	github.com/redis/go-redis/v9 v9.24.1
	github.com/samber/go-singleflightx v1.0.0
	github.com/samber/lo v1.53.0
	github.com/samber/mo v1.17.0
	github.com/samber/oops v1.23.2
	github.com/samber/slog-fiber v1.22.2
	github.com/sethvargo/go-retry v0.7.0
	github.com/sourcegraph/conc v0.3.0
	github.com/spf13/cobra v1.10.2
	github.com/stretchr/testify v1.12.1
	github.com/valkey-io/valkey-go v1.0.81
	go.uber.org/multierr v1.11.0
	golang.org/x/crypto v0.62.0
	golang.org/x/mod v0.43.0
	golang.org/x/net v0.65.0
	golang.org/x/sync v0.25.0
	modernc.org/sqlite v1.64.0
	oras.land/oras-go/v2 v2.7.1
	resty.dev/v3 v3.0.0-rc.4
)

require (
	ariga.io/atlas v1.3.0 // indirect
	filippo.io/edwards25519 v1.2.0 // indirect
	github.com/DmitriyVTitov/size v1.5.0 // indirect
	github.com/Microsoft/go-winio v0.6.4 // indirect
	github.com/apparentlymart/go-textseg/v15 v15.0.0 // indirect
	github.com/apparentlymart/go-textseg/v17 v17.0.1 // indirect
	github.com/arcgolabs/collectionx/graph v1.0.0 // indirect
	github.com/arcgolabs/collectionx/stream v1.0.1 // indirect
	github.com/arcgolabs/pkg/option v0.0.3 // indirect
	github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream v1.8.2 // indirect
	github.com/aws/aws-sdk-go-v2/feature/ec2/imds v1.20.17 // indirect
	github.com/aws/aws-sdk-go-v2/internal/configsources v1.5.20 // indirect
	github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 v2.8.20 // indirect
	github.com/aws/aws-sdk-go-v2/internal/v4a v1.5.20 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding v1.13.32 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/checksum v1.11.21 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/presigned-url v1.14.20 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/s3shared v1.21.2 // indirect
	github.com/aws/aws-sdk-go-v2/service/signin v1.16.3 // indirect
	github.com/aws/aws-sdk-go-v2/service/sso v1.41.3 // indirect
	github.com/aws/aws-sdk-go-v2/service/ssooidc v1.46.3 // indirect
	github.com/aws/aws-sdk-go-v2/service/sts v1.57.3 // indirect
	github.com/beorn7/perks v1.0.1 // indirect
	github.com/bmatcuk/doublestar v1.3.4 // indirect
	github.com/bmatcuk/doublestar/v4 v4.10.4 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/containerd/errdefs v1.0.0 // indirect
	github.com/containerd/errdefs/pkg v0.3.0 // indirect
	github.com/containerd/log v0.2.0 // indirect
	github.com/docker/docker v28.5.2+incompatible // indirect
	github.com/docker/go-connections v0.8.2 // indirect
	github.com/docker/go-units v0.5.0 // indirect
	github.com/felixge/httpsnoop v1.1.0 // indirect
	github.com/fsnotify/fsnotify v1.10.1 // indirect
	github.com/gabriel-vasile/mimetype v1.4.17 // indirect
	github.com/go-chi/chi/v5 v5.5.0 // indirect
	github.com/go-logr/logr v1.4.4 // indirect
	github.com/go-logr/stdr v1.2.2 // indirect
	github.com/go-openapi/inflect v1.0.1 // indirect
	github.com/go-playground/locales v0.14.2 // indirect
	github.com/go-playground/universal-translator v0.18.2 // indirect
	github.com/go-redsync/redsync/v4 v4.18.1 // indirect
	github.com/go-viper/mapstructure/v2 v2.5.0 // indirect
	github.com/gofiber/fiber/v2 v2.52.16 // indirect
	github.com/gofiber/schema v1.11.2 // indirect
	github.com/gofiber/template/v2 v2.1.8 // indirect
	github.com/gofiber/utils/v2 v2.6.6 // indirect
	github.com/google/go-cmp v0.7.0 // indirect
	github.com/hashicorp/go-uuid v1.0.4 // indirect
	github.com/hashicorp/hcl v1.0.0 // indirect
	github.com/hashicorp/hcl/v2 v2.25.0 // indirect
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/joho/godotenv v1.5.1 // indirect
	github.com/jonboulle/clockwork v0.5.0 // indirect
	github.com/klauspost/compress v1.20.5 // indirect
	github.com/knadh/koanf/maps v0.1.3 // indirect
	github.com/knadh/koanf/parsers/hcl v1.0.2 // indirect
	github.com/knadh/koanf/providers/confmap v1.0.1 // indirect
	github.com/knadh/koanf/providers/env/v2 v2.0.2 // indirect
	github.com/knadh/koanf/providers/file v1.2.1 // indirect
	github.com/knadh/koanf/v2 v2.4.1 // indirect
	github.com/leodido/go-urn v1.5.0 // indirect
	github.com/mattn/go-colorable v0.1.16 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/mattn/go-runewidth v0.0.31 // indirect
	github.com/mfridman/interpolate v0.2.0 // indirect
	github.com/mitchellh/copystructure v1.2.0 // indirect
	github.com/mitchellh/go-wordwrap v1.0.1 // indirect
	github.com/mitchellh/reflectwalk v1.0.2 // indirect
	github.com/moby/docker-image-spec v1.3.1 // indirect
	github.com/molecule-man/go-brrr v1.3.2-0.20261101111244-7f3bd1ff320b // indirect
	github.com/munnerz/goautoneg v0.0.0-20191010083416-a7dc8b61c822 // indirect
	github.com/ncruces/go-strftime v1.1.0 // indirect
	github.com/oklog/ulid/v2 v2.1.2 // indirect
	github.com/pandatix/go-abnf v0.5.1 // indirect
	github.com/philhofer/fwd v1.2.1 // indirect
	github.com/prometheus/client_golang v1.25.0 // indirect
	github.com/prometheus/client_model v0.6.3 // indirect
	github.com/prometheus/common v0.73.0 // indirect
	github.com/prometheus/procfs v0.23.0 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	github.com/robfig/cron/v3 v3.0.1 // indirect
	github.com/rs/zerolog v1.35.1 // indirect
	github.com/samber/do/v2 v2.1.0 // indirect
	github.com/samber/go-type-to-string v1.8.0 // indirect
	github.com/samber/hot v0.13.1 // indirect
	github.com/samber/slog-common v0.22.0 // indirect
	github.com/samber/slog-zerolog/v2 v2.9.2 // indirect
	github.com/segmentio/ksuid v1.0.4 // indirect
	github.com/sirupsen/logrus v1.10.2 // indirect
	github.com/spf13/pflag v1.1.0 // indirect
	github.com/stephenafamo/scan v0.9.0 // indirect
	github.com/tinylib/msgp v1.6.5 // indirect
	github.com/valyala/bytebufferpool v1.0.0 // indirect
	github.com/valyala/fasthttp v1.83.0 // indirect
	github.com/zclconf/go-cty v1.19.0 // indirect
	github.com/zclconf/go-cty-yaml v1.2.0 // indirect
	go.opentelemetry.io/auto/sdk v1.2.1 // indirect
	go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp v0.72.0 // indirect
	go.opentelemetry.io/otel v1.47.0 // indirect
	go.opentelemetry.io/otel/log v1.47.0 // indirect
	go.opentelemetry.io/otel/metric v1.47.0 // indirect
	go.opentelemetry.io/otel/trace v1.47.0 // indirect
	go.uber.org/atomic v1.12.0 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	golang.org/x/tools v0.53.0 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
	gopkg.in/natefinch/lumberjack.v2 v2.2.1 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
	modernc.org/libc v1.80.2 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.12.1 // indirect
)
