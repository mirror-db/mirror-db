<script setup lang="ts">
import AptGuidePage from "../apt/AptGuidePage.vue";
import { debianAptGuide } from "./guide";
</script>

<template>
  <AptGuidePage :definition="debianAptGuide" />
</template>
