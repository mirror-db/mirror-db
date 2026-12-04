<script setup lang="ts">
import { reactive, ref, watch } from "vue";
import { Text } from "@/components/acrux-ui/base";
import { CodeBlock, Notice } from "@/components/acrux-ui/display";
import { PageDetail } from "@/components/acrux-ui/page";
import { Button } from "@/components/ui/button";
import {
  FieldDescription,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { DebianComponents, DebianReleases } from "@server/conf/apt/presets/os";

import { MdbEndpoints } from "@/config/endpoints";

import {
  createDebianFormState,
  DebianArchitectures,
  formatDebianError,
} from "./options";
import { renderDebianConfiguration } from "./render";

const form = reactive(createDebianFormState());
const output = ref<Awaited<ReturnType<typeof renderDebianConfiguration>> | null>(null);
const errorMessage = ref("");
let renderGeneration = 0;

const releaseLabels: Record<string, string> = {
  "12": "oldstable",
  "13": "stable",
  "14": "testing",
};

watch(() => form.release, (version) => {
  const defaults = createDebianFormState(version);
  form.suites = defaults.suites;
  form.components = defaults.components;
  form.customSuites = "";
  form.customComponents = "";
});

watch(
  form,
  async (state) => {
    const generation = ++renderGeneration;
    try {
      // A plain object snapshot keeps this render independent of later edits.
      const next = await renderDebianConfiguration(
        { ...state },
        MdbEndpoints.server,
      );
      if (generation !== renderGeneration) return;
      output.value = next;
      errorMessage.value = "";
    } catch (error) {
      if (generation !== renderGeneration) return;
      output.value = null;
      errorMessage.value = formatDebianError(error);
    }
  },
  { deep: true, immediate: true },
);

function downloadText(content: string, filename: string) {
  const url = URL.createObjectURL(new Blob([content], { type: "text/plain;charset=utf-8" }));
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = filename;
  document.body.append(anchor);
  anchor.click();
  anchor.remove();
  URL.revokeObjectURL(url);
}
</script>

<template>
  <PageDetail
    title="Debian APT 配置"
    description="选择版本和软件源，直接在浏览器中生成 deb822 配置与安装脚本。"
    back-to="/"
    back-label="返回首页"
  >
    <div class="grid min-w-0 gap-6 lg:grid-cols-[minmax(0,5fr)_minmax(0,7fr)]">
      <form
        class="flex min-w-0 flex-col gap-5 self-start border border-border p-4"
        action="/guide/debian"
        method="get"
        aria-labelledby="debian-options-title"
        @submit.prevent
      >
        <Text id="debian-options-title" variant="section">软件源选项</Text>

        <FieldSet>
          <FieldLegend>Debian 版本</FieldLegend>
          <FieldLabel
            v-for="release in DebianReleases"
            :key="release.version"
            :for="`release-${release.version}`"
            class="debian-choice flex cursor-pointer items-center gap-2 text-xs"
          >
            <input
              :id="`release-${release.version}`"
              v-model="form.release"
              class="size-6 shrink-0 accent-primary"
              type="radio"
              name="release"
              :value="release.version"
            >
            <span>Debian {{ release.version }} / {{ release.codename }}</span>
            <span class="text-muted-foreground">{{ releaseLabels[release.version] }}</span>
          </FieldLabel>
        </FieldSet>

        <FieldSet aria-describedby="suites-help">
          <FieldLegend>Archive suites</FieldLegend>
          <FieldLabel
            v-for="suite in DebianReleases.find((release) => release.version === form.release)?.suites ?? []"
            :key="suite"
            :for="`suite-${suite}`"
            class="debian-choice flex cursor-pointer items-center gap-2 text-xs"
          >
            <input
              :id="`suite-${suite}`"
              v-model="form.suites"
              class="size-6 shrink-0 accent-primary"
              type="checkbox"
              name="suites"
              :value="suite"
            >
            <span class="font-mono">{{ suite }}</span>
          </FieldLabel>
          <FieldDescription id="suites-help">
            只覆盖 archive stanza；security suite 始终保持固定。
          </FieldDescription>
          <div class="flex flex-col gap-1">
            <FieldLabel for="custom-suites" class="text-xs">额外 suites（逗号分隔）</FieldLabel>
            <Input
              id="custom-suites"
              v-model="form.customSuites"
              name="custom-suites"
              autocomplete="off"
              autocapitalize="none"
              spellcheck="false"
              placeholder="例如：sid"
              aria-describedby="suites-help"
            />
          </div>
        </FieldSet>

        <FieldSet>
          <FieldLegend>Components</FieldLegend>
          <FieldLabel
            v-for="component in DebianComponents"
            :key="component"
            :for="`component-${component}`"
            class="debian-choice flex cursor-pointer items-center gap-2 text-xs"
          >
            <input
              :id="`component-${component}`"
              v-model="form.components"
              class="size-6 shrink-0 accent-primary"
              type="checkbox"
              name="components"
              :value="component"
            >
            <span class="font-mono">{{ component }}</span>
          </FieldLabel>
          <div class="mt-1 flex flex-col gap-1">
            <FieldLabel for="custom-components" class="text-xs">额外 components（逗号分隔）</FieldLabel>
            <Input
              id="custom-components"
              v-model="form.customComponents"
              name="custom-components"
              autocomplete="off"
              autocapitalize="none"
              spellcheck="false"
            />
          </div>
        </FieldSet>

        <FieldSet aria-describedby="architectures-help">
          <FieldLegend>Architectures</FieldLegend>
          <FieldDescription id="architectures-help">
            不选择时省略该字段，由 APT 使用系统原生架构。
          </FieldDescription>
          <div class="grid grid-cols-2 gap-x-3">
            <FieldLabel
              v-for="architecture in DebianArchitectures"
              :key="architecture"
              :for="`architecture-${architecture}`"
              class="debian-choice flex cursor-pointer items-center gap-2 text-xs"
            >
              <input
                :id="`architecture-${architecture}`"
                v-model="form.architectures"
                class="size-6 shrink-0 accent-primary"
                type="checkbox"
                name="architectures"
                :value="architecture"
              >
              <span class="font-mono">{{ architecture }}</span>
            </FieldLabel>
          </div>
          <div class="mt-1 flex flex-col gap-1">
            <FieldLabel for="custom-architectures" class="text-xs">额外 architectures（逗号分隔）</FieldLabel>
            <Input
              id="custom-architectures"
              v-model="form.customArchitectures"
              name="custom-architectures"
              autocomplete="off"
              autocapitalize="none"
              spellcheck="false"
            />
          </div>
        </FieldSet>

        <FieldSet>
          <FieldLegend>协议</FieldLegend>
          <div class="flex gap-4">
            <FieldLabel for="protocol-https" class="debian-choice flex cursor-pointer items-center gap-2 text-xs">
              <input
                id="protocol-https"
                v-model="form.protocol"
                class="size-6 shrink-0 accent-primary"
                type="radio"
                name="protocol"
                value="https"
              >
              HTTPS
            </FieldLabel>
            <FieldLabel for="protocol-http" class="debian-choice flex cursor-pointer items-center gap-2 text-xs">
              <input
                id="protocol-http"
                v-model="form.protocol"
                class="size-6 shrink-0 accent-primary"
                type="radio"
                name="protocol"
                value="http"
              >
              HTTP
            </FieldLabel>
          </div>
        </FieldSet>
      </form>

      <section class="flex min-w-0 flex-col gap-4" aria-labelledby="debian-output-title">
        <div>
          <Text id="debian-output-title" variant="section">生成结果</Text>
          <Text variant="muted" class="mt-1">
            配置在本地生成，没有请求 APT conf 接口。安装脚本需要 root 权限，并使用系统已有的
            <Text variant="inlineCode">debian-archive-keyring.gpg</Text>。
          </Text>
        </div>

        <Notice v-if="errorMessage" tone="error" title="无法生成配置">
          {{ errorMessage }}
        </Notice>

        <template v-if="output">
          <div class="flex min-w-0 flex-col gap-2">
            <div class="flex items-center justify-between gap-3">
              <Text variant="subsection">deb822 配置</Text>
              <Button
                type="button"
                variant="secondary"
                size="sm"
                @click="downloadText(output.source, output.filename)"
              >
                下载 .sources
              </Button>
            </div>
            <CodeBlock
              :value="output.source"
              :label="output.filename"
              :copy-label="`复制 ${output.filename}`"
              max-height="20rem"
            />
          </div>

          <div class="flex min-w-0 flex-col gap-2">
            <div class="flex items-center justify-between gap-3">
              <Text variant="subsection">Bash 安装脚本</Text>
              <Button
                type="button"
                variant="secondary"
                size="sm"
                @click="downloadText(output.script, output.filename.replace('.sources', '.sh'))"
              >
                下载脚本
              </Button>
            </div>
            <CodeBlock
              :value="output.script"
              label="以 root 身份执行；不会自动运行 apt update"
              copy-label="复制 Debian 安装脚本"
              max-height="16rem"
            />
          </div>
        </template>
      </section>
    </div>
  </PageDetail>
</template>

<style scoped>
.debian-choice {
  min-height: 24px;
}
</style>
