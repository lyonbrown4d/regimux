server {
  listen = ":8080"
  public_url = "http://localhost:8080"
  read_timeout = "30s"
  write_timeout = "0s"
  idle_timeout = "120s"

  middleware {
    request_id {
      enabled = true
      header = "X-Request-ID"
    }

    request_logger {
      enabled = false
    }

    healthcheck {
      enabled = true
      liveness_path = "/livez"
      readiness_path = "/readyz"
    }

    etag {
      enabled = true
    }

    security_headers {
      enabled = true
      cross_origin_embedder_policy = "unsafe-none"
    }

    compress {
      enabled = true
      level = "default"
    }
  }
}

auth {
  enabled = false
  service = "regimux"
  issuer = "regimux"
  realm = ""
  token_secret = ""
  token_ttl = "15m"
}

log {
  level = "info"
  console = true
  add_caller = false
}

cache {
  backend = ""
  prefix = "regimux"
  default_ttl = "10m"

  memory {
    # Zero uses the bounded default of 10000 entries; positive values override it.
    max_items = 10000
    # Zero uses the bounded default of 64 MiB; positive values override it.
    max_bytes = 67108864
  }

  redis {
    addrs = ["127.0.0.1:6379"]
    username = ""
    password = ""
    db = 0
  }

  valkey {
    addrs = ["127.0.0.1:6379"]
    username = ""
    password = ""
    db = 0
  }

  manifest {
    tag_ttl = "10m"
    stale_if_error = true
    max_stale = "168h"
  }

  blob {
    stream_and_cache = true

    small_cache {
      enabled = false
      max_size_bytes = 4194304
      ttl = "24h"
    }
  }

  tags {
    ttl = "5m"
    max_page_size = 1000
  }

  referrers {
    ttl = "5m"
    fallback_tag = true
  }
}

store {
  meta {
    driver = "sqlite"
    dsn = ""
    path = "data/regimux.db"
  }

  object {
    driver = "local"
    path = "data/objects"

    # S3-compatible object storage example:
    #
    # driver = "s3"
    # path = ""
    #
    # s3 {
    #   bucket = "regimux-objects"
    #   prefix = "cache"
    #   region = "us-east-1"
    #   endpoint = "http://minio:9000"
    #   access_key_id = "regimux"
    #   secret_access_key = "change-me"
    #   session_token = ""
    #   profile = ""
    #   force_path_style = true
    #   part_size = 16777216
    #   upload_concurrency = 4
    #   max_concurrent_uploads = 16 # Shared across objects; parts stream from seekable sources.
    # }
    #
    # The local L1 is available only with the S3 driver and is disabled by default.
    # Keep this directory private to this RegiMux instance.
    # disk_cache {
    #   enabled = true
    #   directory = "./data/object-cache"
    #   max_bytes = 10737418240
    #   max_object_bytes = 1073741824
    #   max_entries = 10000
    #   max_concurrent_fills = 4
    #   ttl = "24h"
    # }
  }
}

scheduler {
  enabled = true
  distributed_lock = true
  lock_ttl = "5m"

  cleanup {
    enabled = true
    cron = "0 3 * * *"
    timezone = "Asia/Shanghai"
    interval = "0s"
    unused_for = "168h"
    max_scan = 0
    max_deletes = 1000
    max_bytes = 0
    target_bytes = 0
    # The cleanup pass skips safely if either full metadata snapshot limit is exceeded.
    metadata_max_records = 100000
    metadata_max_bytes = 33554432
    dry_run = false
    distributed = true
  }

  prefetch {
    enabled = false
    interval = "30m"
    max_records = 200
    min_pull_count = 2
    tags_page_size = 1000
    max_candidates_per_repo = 3
    max_version_distance = 5
    distributed = true
  }
}

worker {
  # Default is runtime CPU count * 2 + 1; tune this for network IO.
  # io_concurrency = 17
  lease_concurrency = 64
}

docker {
  enabled = false
  host = ""
  observe = true

  prewarm {
    enabled = false
    registry = ""
    alias = "hub"
    images = []
    timeout = "10m"
    platform = ""
  }
}

default_container_alias = "hub"

container {
  hub {
    registry = "https://registry-1.docker.io"
    mirrors = [
      "https://mirror.example.com",
      "https://docker.1ms.run",
      "https://dockerproxy.net",
      "https://proxy.vvvv.ee",
      "https://dockerproxy.link",
    ]
    mirror_policy = "ordered"
    default_namespace = "library"
    tag_ttl = "10m"

    blob {
      mirror_policy = "latency"
      top_n = 3
      max_concurrency_per_endpoint = 0
      max_concurrent_attempts = 1
    }

    probe {
      enabled = true
      interval = "30s"
      timeout = "3s"
      cooldown = "2m"
      jitter = "5s"
    }

    auth {
      type = "anonymous"
    }

    http {
      timeout = "0s"

      http2 {
        enabled = false
      }

      retry {
        enabled = true
        max_retries = 2
        wait_min = "100ms"
        wait_max = "1s"
      }
    }
  }

  ghcr {
    registry = "https://ghcr.io"
    tag_ttl = "5m"

    auth {
      type = "anonymous"
    }

    http {
      timeout = "0s"

      http2 {
        enabled = false
      }

      retry {
        enabled = true
        max_retries = 2
        wait_min = "100ms"
        wait_max = "1s"
      }
    }
  }

  quay {
    registry = "https://quay.io"
    tag_ttl = "5m"

    auth {
      type = "anonymous"
    }

    http {
      timeout = "0s"

      http2 {
        enabled = false
      }

      retry {
        enabled = true
        max_retries = 2
        wait_min = "100ms"
        wait_max = "1s"
      }
    }
  }

  k8s {
    registry = "https://registry.k8s.io"
    tag_ttl = "30m"

    auth {
      type = "anonymous"
    }

    http {
      timeout = "0s"

      http2 {
        enabled = false
      }

      retry {
        enabled = true
        max_retries = 2
        wait_min = "100ms"
        wait_max = "1s"
      }
    }
  }
}

go {
  default {
    registry = "https://proxy.golang.org"

    probe {
      enabled = false
      interval = "1m"
      timeout = "3s"
      cooldown = "2m"
      jitter = "10s"
    }

    auth {
      type = "anonymous"
    }

    http {
      timeout = "0s"

      retry {
        enabled = true
        max_retries = 2
        wait_min = "100ms"
        wait_max = "1s"
      }
    }
  }
}

npm {
  default {
    registry = "https://registry.npmjs.org"
    tag_ttl = "5m"

    probe {
      enabled = false
      interval = "1m"
      timeout = "3s"
      cooldown = "2m"
      jitter = "10s"
    }

    auth {
      type = "anonymous"
    }

    http {
      timeout = "0s"

      retry {
        enabled = true
        max_retries = 2
        wait_min = "100ms"
        wait_max = "1s"
      }
    }
  }
}

pypi {
  default {
    registry = "https://pypi.org"

    probe {
      enabled = false
      interval = "1m"
      timeout = "3s"
      cooldown = "2m"
      jitter = "10s"
    }

    auth {
      type = "anonymous"
    }

    http {
      timeout = "0s"

      retry {
        enabled = true
        max_retries = 2
        wait_min = "100ms"
        wait_max = "1s"
      }
    }
  }
}

maven {
  central {
    registry = "https://repo.maven.apache.org/maven2"
    tag_ttl = "5m"

    probe {
      enabled = false
      interval = "1m"
      timeout = "3s"
      cooldown = "2m"
      jitter = "10s"
    }

    auth {
      type = "anonymous"
    }

    http {
      timeout = "0s"

      retry {
        enabled = true
        max_retries = 2
        wait_min = "100ms"
        wait_max = "1s"
      }
    }
  }
}

# Maven groups aggregate independent repositories under one logical alias.
# Requests use /maven/{name}/...; group and upstream aliases share one namespace and must be unique.
# Members are searched in order; mirrors remain same-content failover endpoints.
#
# maven_groups {
#   public {
#     members = ["central", "gradle_plugins", "spring"]
#     fallback_on_error = false
#     metadata_policy = "merge"
#   }
# }
#
dist {
  gradle {
    registry = "https://services.gradle.org/distributions"
    # Optional internal or regional mirrors for Gradle distributions.
    # mirrors = ["https://dist-cache.example.com/gradle"]
    mirror_policy = "ordered"
    tag_ttl = "24h"
    allow = [
      "gradle-*-bin.zip",
      "gradle-*-all.zip",
      "gradle-*-bin.zip.sha256",
      "gradle-*-all.zip.sha256",
    ]

    probe {
      enabled = false
      interval = "1m"
      timeout = "3s"
      cooldown = "2m"
      jitter = "10s"
    }

    auth {
      type = "anonymous"
    }

    http {
      timeout = "0s"

      retry {
        enabled = true
        max_retries = 2
        wait_min = "100ms"
        wait_max = "1s"
      }
    }
  }

  # Example: npm-installed Electron can point electron_mirror or ELECTRON_MIRROR
  # at http://<regimux>/dist/electron/ without any npm proxy rewrite.
  #
  # electron {
  #   registry = "https://github.com/electron/electron/releases/download"
  #   mirrors = ["https://dist-cache.example.com/electron"]
  #   mirror_policy = "ordered"
  #   allow = [
  #     "v*/electron-v*",
  #     "v*/SHASUMS256.txt",
  #     "v*/SHASUMS256.txt.sig",
  #   ]
  # }
  #
  # playwright {
  #   registry = "https://cdn.playwright.dev"
  #   mirrors = ["https://dist-cache.example.com/playwright"]
  #   mirror_policy = "ordered"
  #   allow = ["builds/*", "dbazure/download/playwright/*"]
  # }
  #
  # cypress {
  #   registry = "https://download.cypress.io"
  #   mirrors = ["https://dist-cache.example.com/cypress"]
  #   mirror_policy = "ordered"
  #   allow = ["desktop", "desktop.json", "desktop/*"]
  # }
  #
  # nodejs {
  #   registry = "https://nodejs.org/download/release"
  #   mirrors = ["https://dist-cache.example.com/nodejs"]
  #   mirror_policy = "ordered"
  #   allow = ["v*/node-v*", "v*/SHASUMS256.txt", "index.json", "index.tab"]
  # }
  #
  # hashicorp {
  #   registry = "https://releases.hashicorp.com"
  #   mirrors = ["https://dist-cache.example.com/hashicorp"]
  #   mirror_policy = "ordered"
  #   allow = [
  #     "terraform/*",
  #     "vault/*",
  #     "consul/*",
  #     "nomad/*",
  #   ]
  # }
}
