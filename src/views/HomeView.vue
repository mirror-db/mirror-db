<script setup lang="ts">
import DebianIcon from "@iconify-vue/selfhst/debian";
import { Text } from "@/components/acrux-ui/base";

import ModuleCard from "@/components/ModuleCard.vue";
import { MdbServer } from "@/config/endpoints";
</script>

<template>
  <section class="mx-auto flex w-full max-w-5xl flex-col gap-8 px-4 py-8">
    <header class="flex flex-col gap-2">
      <Text variant="h1">mirror-db</Text>
      <Text variant="lead">面向软件包与镜像仓库的免登录镜像服务。</Text>
      <Text variant="muted">
        当前站点：<Text variant="inlineCode">{{ MdbServer }}</Text>
      </Text>
    </header>

    <nav aria-label="配置工具">
      <ul class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
        <li>
          <ModuleCard
            to="/guide/debian"
            title="Debian APT 配置"
            description="选择版本、组件和架构，生成 deb822 配置与安装脚本。"
            :icon="DebianIcon"
          />
        </li>
      </ul>
    </nav>
  </section>
</template>
