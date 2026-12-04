<script setup lang="ts">
import AboutContent from "./AboutContent.md";
</script>

<template>
  <article
    class="mx-auto flex w-full max-w-3xl flex-col px-4 py-8 text-xs leading-relaxed [&_h1]:mb-4 [&_h1]:text-2xl [&_h1]:font-semibold [&_h1]:tracking-tight [&_h2]:mt-6 [&_h2]:mb-2 [&_h2]:text-xl [&_h2]:font-semibold [&_h2]:tracking-tight [&_p]:my-3 [&_ul]:my-3 [&_ul]:ml-5 [&_ul]:list-disc [&_li]:mt-1 [&_code]:bg-muted [&_code]:px-1 [&_code]:py-0.5 [&_code]:font-mono [&_code]:text-xs"
  >
    <AboutContent />
  </article>
</template>
