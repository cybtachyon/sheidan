<template>
  <article class="fixture">
    <h2 v-for="entity in entities" :key="entity.id">{{ entity.title }}</h2>
    <p v-for="entity in entities" :key="entity.id + '-body'">{{ entity.body }}</p>
  </article>
</template>

<script setup lang="ts">
import { computed } from 'vue';
import { useSheidanStore } from '@sheidan/core';

const store = useSheidanStore();
const entities = computed(() =>
  Object.entries(store.entities).map(([id, fields]) => ({ id, ...(fields as Record<string, unknown>) })),
);
</script>

<style scoped>
.fixture {
  padding: 1rem;
}
</style>
