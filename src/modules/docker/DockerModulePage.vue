<script setup lang="ts">
import { Text } from "@geektr.cloud/acrux-ui/base";
import { Notice } from "@geektr.cloud/acrux-ui/display";
import { PageDetail } from "@geektr.cloud/acrux-ui/page";
import { Form } from "@/components/acrux-ui/actions";
import { Card, CodeBlock } from "@/components/acrux-ui/display";
import { ChoiceGroup, ChoiceItem } from "@/components/acrux-ui/fields";
import {
  FieldDescription,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";

import { MdbEndpoints } from "@/config/endpoints";

import { DockerPackages } from "./script";
import { useDockerScript } from "./useDockerScript";

const dockerMirror = MdbEndpoints.oci.dcr;
const { form, script, errorMessage, evaluating } = useDockerScript(MdbEndpoints);
</script>

<template>
  <PageDetail
    title="Docker 安装配置"
    description="生成适用于 Debian 和 Ubuntu 的 Docker CE 安装脚本。"
    back-to="/"
    back-label="返回首页"
  >
    <div class="grid min-w-0 gap-6 lg:grid-cols-[minmax(0,5fr)_minmax(0,7fr)]">
      <Form class="self-start" action="/guide/docker" method="get" @submit.prevent>
        <Card title="Docker 选项">
          <FieldSet>
            <FieldLegend>Daemon</FieldLegend>
            <FieldDescription>
              可选配置会写入 <Text variant="inlineCode">/etc/docker/daemon.json</Text>。
            </FieldDescription>
            <ChoiceGroup v-model="form.options" multiple name="options">
              <ChoiceItem
                value="mirror"
                label="Use Mirror"
                :description="dockerMirror"
              />
              <ChoiceItem
                value="tinyLog"
                label="Tiny Log"
                description="64 MiB × 4"
              />
            </ChoiceGroup>
          </FieldSet>

          <FieldSet>
            <FieldLegend>Packages</FieldLegend>
            <FieldDescription>
              选择需要通过 Docker CE APT 仓库安装的软件包。
            </FieldDescription>
            <ChoiceGroup v-model="form.packages" multiple name="packages">
              <ChoiceItem
                v-for="name in DockerPackages"
                :key="name"
                :value="name"
                :label="name"
              />
            </ChoiceGroup>
          </FieldSet>
        </Card>
      </Form>

      <Card class="self-start" role="region" :aria-busy="evaluating">
        <template #title>Bash 安装脚本</template>
        <template #description>
          自动探测 <Text variant="inlineCode">/etc/os-release</Text> 中的 Debian / Ubuntu
          和版本代号，以 root 身份执行。
        </template>

        <Notice
          v-if="evaluating && !script"
          tone="info"
          title="正在获取 Docker 签名证书…"
        />

        <Notice v-if="errorMessage" tone="error" title="无法生成脚本">
          {{ errorMessage }}
        </Notice>

        <CodeBlock
          v-if="script"
          :value="script"
          language="bash"
          label="以 root 身份执行；会更新 APT 索引并安装所选软件包"
          copy-label="复制 Docker 安装脚本"
          max-height="32rem"
        />
      </Card>
    </div>
  </PageDetail>
</template>
