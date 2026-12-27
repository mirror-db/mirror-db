<script setup lang="ts">
import { computed } from "vue";
import { PageDetail } from "@/components/acrux-ui/page";
import { Card, CodeBlock } from "@/components/acrux-ui/display";
import { MdbEndpoints } from "@/config/endpoints";

const scriptUrl = computed(() => `${MdbEndpoints.server}/scripts/use-gget`);

const exampleScript = computed(() => `# 加载 use-gget：下载 /tmp/gget/gget，校验 sha256，并加入 PATH。
# 有 HTTP_PROXY/HTTPS_PROXY 时从 GitHub 官方地址下载；
# 无代理时从 ${MdbEndpoints.server}/scripts/use-gget/gget-<amd64|arm64> 下载，
# 并自动导出 GH_PROXY=${MdbEndpoints.server}/gh-proxy。
source <(curl -fsSL ${scriptUrl.value})
# 脚本同时 export GH_INSTALL_GLOBAL=true。

# 安装 GitHub Release 资产：owner/repo@version；省略 @version 等同 @latest。
gget BurntSushi/ripgrep@14.1.1
gget cli/cli@latest

# 目标目录优先级：
#   --path DIRECTORY > --global/-g > GH_INSTALL_PATH > GH_INSTALL_GLOBAL=true > ~/.local/bin
# --path 与 --global/-g 互斥；--global/-g 等价于 --path /usr/local/bin。
gget owner/repo@latest --path /opt/tools
gget owner/repo@latest --global            # 或 -g
GH_INSTALL_PATH=/opt/tools gget owner/repo@latest
GH_INSTALL_GLOBAL=true gget owner/repo@latest

# 资产选择（默认按 Linux、架构、libc、归档格式和仓库名评分）：
#   --asset GLOB          按锚定且区分大小写的 * / ? glob 选择，替换自动评分
#   --matching TEXT       评分前要求资产名包含区分大小写的子串
#   --matching-regex RE   评分前要求资产名匹配 Go 正则，可与 --matching 同时使用
#   --libc gnu|glibc|musl 按 Linux libc 规则选择并严格过滤
gget owner/repo@latest --asset '*linux_amd64*'
gget owner/repo@latest --matching linux
gget owner/repo@latest --matching-regex 'linux.*(x86_64|amd64)'
gget owner/repo@latest --libc musl

# 网络：
#   HTTP_PROXY / HTTPS_PROXY（含小写形式）配置 HTTP 传输；
#   GH_PROXY 只给初始 GitHub API 与浏览器资产 URL 加前缀，重定向不会重复加前缀；
#   GH_TOKEN / GITHUB_TOKEN 用于 GitHub API 鉴权（GH_TOKEN 优先），token 不会发给
#   GH_PROXY 或下载 CDN。
GH_PROXY=${MdbEndpoints.server}/gh-proxy gget owner/repo@latest
GH_TOKEN=ghp_xxx gget owner/repo@latest

# 符号链接：
#   归档默认拒绝越出安装目录的符号链接；--allow-symlink-escape 或
#   GH_ALLOW_SYMLINK_ESCAPE=true 允许保留指向外部的链接，但仍不会跟随它们写入外部。
gget owner/repo@latest --allow-symlink-escape
GH_ALLOW_SYMLINK_ESCAPE=true gget owner/repo@latest
`);
</script>

<template>
  <PageDetail
    title="gget 使用脚本"
    :description="`source <(curl -fsSL ${scriptUrl})`"
    back-to="/"
    back-label="返回首页"
  >
    <Card title="实例脚本" :description="`加载地址：${scriptUrl}`">
      <CodeBlock
        :value="exampleScript"
        language="bash"
        label="可用选项与示例"
        copy-label="复制 gget 示例脚本"
        max-height="70vh"
      />
    </Card>
  </PageDetail>
</template>
