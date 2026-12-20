<template>
  <main class="note-detail">
    <p v-if="!note"><a href="/notes">Back to notes</a></p>
    <template v-else>
      <h1>{{ note.title }}</h1>
      <time v-if="note.updatedAt" :datetime="note.updatedAt">{{ note.updatedAt }}</time>
      <p>{{ note.body }}</p>
      <p><a href="/notes">Back to notes</a></p>
    </template>
  </main>
</template>

<script setup lang="ts">
import { computed } from 'vue';
import { useSheidanStore } from '@sheidan/core';

// NoteDetail projects one note from the Pinia store. The
// optional entityId prop selects it directly; when the host
// renders the detail view with a single-entity hydration
// payload (the TASK-014 contract), the most recently updated
// note in the payload is shown instead. Like NoteList it
// reads @sync fields only — no @server or @client state.
const props = defineProps<{ entityId?: string }>();
const store = useSheidanStore();

function asString(value: unknown): string {
  return typeof value === 'string' ? value : '';
}

const note = computed(() => {
  const record = props.entityId
    ? store.getEntity(props.entityId)
    : Object.entries(store.entities)
        .filter(([, fields]) => asString(fields.title) !== '' || asString(fields.body) !== '')
        .sort(([, a], [, b]) => asString(b.updatedAt).localeCompare(asString(a.updatedAt)))[0];
  if (!record) return undefined;
  return {
    title: asString(record.title),
    body: asString(record.body),
    updatedAt: asString(record.updatedAt),
  };
});
</script>

<style scoped>
.note-detail {
  max-width: 42rem;
  margin: 0 auto;
  padding: 1rem;
}

.note-detail time {
  display: block;
  color: #666;
  font-size: 0.875rem;
}
</style>
