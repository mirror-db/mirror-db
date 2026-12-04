<script setup lang="ts">
import AptGuidePage from "../apt/AptGuidePage.vue";
import { ubuntuAptGuide } from "./guide";
</script>

<template>
  <AptGuidePage :definition="ubuntuAptGuide" />
</template>
