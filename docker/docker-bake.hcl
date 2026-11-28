variable "APP_VERSION" {
  default = "dev"
}

variable "IMAGE_REPO" {
  default = "ghcr.io/matriphe/lrs"
}

variable "BASE_REPO" {
  default = "ghcr.io/matriphe/lrs-base"
}

group "default" {
  targets = ["base", "app"]
}

target "base" {
  context    = "."
  dockerfile = "docker/base.Dockerfile"
  platforms  = ["linux/amd64", "linux/arm64"]
  tags       = ["${BASE_REPO}:latest"]
}

target "app" {
  context    = "."
  dockerfile = "docker/Dockerfile"
  contexts   = { runtime = "target:base" }
  args       = { APP_VERSION = APP_VERSION }
  platforms  = ["linux/amd64", "linux/arm64"]
  tags       = ["${IMAGE_REPO}:${APP_VERSION}", "${IMAGE_REPO}:latest"]
  labels = {
    "org.opencontainers.image.source"  = "https://github.com/matriphe/label-retour-splitter"
    "org.opencontainers.image.version" = APP_VERSION
  }
}
