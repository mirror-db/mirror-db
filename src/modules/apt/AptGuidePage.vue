<script setup lang="ts">
import { computed } from "vue";
import { Text } from "@geektr.cloud/acrux-ui/base";
import { Notice } from "@geektr.cloud/acrux-ui/display";
import { PageDetail } from "@geektr.cloud/acrux-ui/page";
import { Form } from "@/components/acrux-ui/actions";
import { Card, CodeBlock } from "@/components/acrux-ui/display";
import { ChoiceGroup, ChoiceItem } from "@/components/acrux-ui/fields";
import {
  FieldDescription,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";

import { MdbEndpoints } from "@/config/endpoints";

import { getAptRelease } from "./options";
import type { AptGuideDefinition } from "./types";
import { useAptConfiguration } from "./useAptConfiguration";

const props = defineProps<{ definition: AptGuideDefinition }>();
const { form, release, output, errorMessage, evaluating } =
  useAptConfiguration(props.definition, MdbEndpoints.server);
const selectedRelease = computed(() =>
  getAptRelease(props.definition, form.release),
);
const customSuitePlaceholder = computed(() =>
  props.definition.customSuiteExample
  ?? `例如：${selectedRelease.value.codename}-proposed`,
);
</script>

<template>
  <PageDetail
    :title="`${definition.name} APT 配置`"
    description="选择版本和软件源，直接在浏览器中生成 deb822 配置与安装脚本。"
    back-to="/"
    back-label="返回首页"
  >
    <div class="grid min-w-0 gap-6 lg:grid-cols-[minmax(0,5fr)_minmax(0,7fr)]">
      <Form
        class="self-start"
        :action="`/guide/${definition.id}`"
        method="get"
        @submit.prevent
      >
        <Card title="软件源选项">
          <FieldSet>
            <FieldLegend>{{ definition.name }} 版本</FieldLegend>
            <ChoiceGroup v-model="release" name="release">
              <ChoiceItem
                v-for="item in definition.releases"
                :key="item.version"
                :value="item.version"
                :label="`${definition.name} ${item.version} / ${item.codename}`"
                :description="definition.releaseLabels?.[item.version]"
              />
            </ChoiceGroup>
          </FieldSet>

          <FieldSet aria-describedby="suites-help">
            <FieldLegend>{{ definition.suitesLegend }}</FieldLegend>
            <ChoiceGroup v-model="form.suites" multiple name="suites">
              <ChoiceItem
                v-for="suite in selectedRelease.suites"
                :key="suite"
                :value="suite"
                :label="suite"
              />
            </ChoiceGroup>
            <FieldDescription id="suites-help">
              {{ definition.suitesDescription }}
            </FieldDescription>
            <div class="flex flex-col gap-1">
              <FieldLabel for="custom-suites" class="text-xs">额外 suites（逗号分隔）</FieldLabel>
              <Input
                id="custom-suites"
                v-model="form.customSuites"
                name="custom-suites"
                autocomplete="off"
                autocorrect="off"
                autocapitalize="none"
                spellcheck="false"
                :placeholder="customSuitePlaceholder"
                aria-describedby="suites-help"
              />
            </div>
          </FieldSet>

          <FieldSet>
            <FieldLegend>Components</FieldLegend>
            <ChoiceGroup v-model="form.components" multiple name="components">
              <ChoiceItem
                v-for="component in definition.components"
                :key="component"
                :value="component"
                :label="component"
              />
            </ChoiceGroup>
            <div class="mt-1 flex flex-col gap-1">
              <FieldLabel for="custom-components" class="text-xs">额外 components（逗号分隔）</FieldLabel>
              <Input
                id="custom-components"
                v-model="form.customComponents"
                name="custom-components"
                autocomplete="off"
                autocorrect="off"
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
            <ChoiceGroup v-model="form.architectures" multiple name="architectures">
              <ChoiceItem
                v-for="architecture in definition.architectures"
                :key="architecture"
                :value="architecture"
                :label="architecture"
              />
            </ChoiceGroup>
            <div class="mt-1 flex flex-col gap-1">
              <FieldLabel for="custom-architectures" class="text-xs">额外 architectures（逗号分隔）</FieldLabel>
              <Input
                id="custom-architectures"
                v-model="form.customArchitectures"
                name="custom-architectures"
                autocomplete="off"
                autocorrect="off"
                autocapitalize="none"
                spellcheck="false"
              />
            </div>
          </FieldSet>

          <FieldSet>
            <FieldLegend>协议</FieldLegend>
            <ChoiceGroup v-model="form.protocol" name="protocol">
              <ChoiceItem value="https" label="HTTPS" />
              <ChoiceItem value="http" label="HTTP" />
            </ChoiceGroup>
          </FieldSet>
        </Card>
      </Form>

      <Card class="self-start" role="region" :aria-busy="evaluating">
        <template #title>生成结果</template>
        <template #description>
          配置在本地生成，没有请求 APT conf 接口。安装脚本需要 root 权限，并使用系统已有的
          <Text variant="inlineCode">{{ definition.keyringFilename }}</Text>。
        </template>

        <Notice v-if="errorMessage" tone="error" title="无法生成配置">
          {{ errorMessage }}
        </Notice>

        <template v-if="output">
          <div class="flex min-w-0 flex-col gap-2">
            <Text variant="subsection">deb822 配置</Text>
            <CodeBlock
              :value="output.source"
              :copy-label="`复制 ${output.filename}`"
              download
              :download-filename="output.filename"
              :download-label="`下载 ${output.filename}`"
              download-show-filename
              max-height="20rem"
            />
          </div>

          <div class="flex min-w-0 flex-col gap-2">
            <Text variant="subsection">Bash 安装脚本</Text>
            <CodeBlock
              :value="output.script"
              language="bash"
              label="以 root 身份执行；不会自动运行 apt update"
              :copy-label="`复制 ${definition.name} 安装脚本`"
              max-height="16rem"
            />
          </div>
        </template>
      </Card>
    </div>
  </PageDetail>
</template>
