<script setup lang="ts">
import { Text } from "../base";

defineOptions({ name: "FieldError", inheritAttrs: false });
</script>

<template>
  <Text v-bind="$attrs" role="alert" class="text-destructive text-xs">
    <slot />
  </Text>
</template>
