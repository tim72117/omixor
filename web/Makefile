# 前端的建置入口;CI 與 server/Dockerfile 直接用 npm。
.PHONY: build typecheck test

# node_modules 不在時先 npm ci
node_modules: package-lock.json
	npm ci

build: node_modules
	npm run build

typecheck: node_modules
	npm run typecheck

test: node_modules
	npm test
