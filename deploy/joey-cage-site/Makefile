.DEFAULT_GOAL := help
.PHONY: release check-staged image push docker-allx deploy lint test help

REGISTRY ?= harbor.123u.com/aigc
IMAGE    ?= $(REGISTRY)/joey-cage-site
PLATFORM ?= linux/amd64
# Default tag: the staged release version plus a timestamp, so every push is unique.
RELEASE_VERSION = $(shell node -e 'try{process.stdout.write(require("./releases/releases.json")[0].tag_name.slice(1))}catch{}')
ifeq ($(origin TAG),undefined)
TAG := $(if $(RELEASE_VERSION),$(RELEASE_VERSION)-$(shell date +%Y%m%d%H%M%S),latest)
endif
LATEST_TAG := $(if $(filter latest,$(TAG)),,-t $(IMAGE):latest)

# make release VERSION=0.2.5-joey.1 MAC=/path/Cage.dmg WINDOWS=/path/setup.exe [NOTES=notes.md]
release:
	node scripts/stage-release.mjs --version "$(VERSION)" \
		$(if $(MAC),--mac "$(MAC)") $(if $(WINDOWS),--windows "$(WINDOWS)") $(if $(NOTES),--notes "$(NOTES)")

check-staged:
	@test -s releases/releases.json -a -s releases/releases.json.sig || { echo 'No staged release: run make release first.' >&2; exit 1; }

image: check-staged
	docker buildx build --platform $(PLATFORM) --load -t $(IMAGE):$(TAG) -f Dockerfile .

push: check-staged
	docker buildx build --platform $(PLATFORM) --push -t $(IMAGE):$(TAG) -f Dockerfile .

docker-allx: check-staged
	docker buildx build --platform $(PLATFORM) --push -t $(IMAGE):$(TAG) $(LATEST_TAG) -f Dockerfile .
	@echo "pushed $(IMAGE):$(TAG)"

deploy:
	codo_image_tag=$(TAG) bash ./cd/deploy_joey_cage_site.sh

test:
	node --test scripts/*.test.mjs

lint:
	bash -n ci/build_joey_cage_site.sh
	bash -n cd/deploy_joey_cage_site.sh
	helm lint ./chart/joey-cage-site
	helm template joey-cage-site ./chart/joey-cage-site --namespace joey-cage > /dev/null

help:
	@echo "joey-cage-site（Cage-Joey 落地页 + 更新服务器，仅生产环境 joey-cage.123u.com）:"
	@echo "  make release VERSION=x MAC=dmg WINDOWS=exe   暂存并签名一个发布版本到 releases/"
	@echo "  make image TAG=xxx          构建本地镜像"
	@echo "  make push TAG=xxx           只推送指定 tag"
	@echo "  make docker-allx TAG=xxx    推送指定 tag，同时更新 latest"
	@echo "  make deploy TAG=xxx         Helm 部署到 joey-cage"
	@echo "  make test / make lint       暂存脚本测试 / 脚本与 Helm 模板检查"
	@echo "  IMAGE=$(IMAGE)  PLATFORM=$(PLATFORM)"
