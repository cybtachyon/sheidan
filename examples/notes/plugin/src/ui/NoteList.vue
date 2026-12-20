<template>
  <main class="note-list">
    <h1>Notes</h1>
    <p v-if="notes.length === 0" class="empty">No notes yet.</p>
    <ul v-else>
      <li v-for="note in notes" :key="note.id">
        <a :href="`/note/${note.id}`">{{ note.title }}</a>
        <time v-if="note.updatedAt" :datetime="note.updatedAt">{{ note.updatedAt }}</time>
        <p v-if="note.body">{{ note.body }}</p>
      </li>
    </ul>
  </main>
</template>

<script setup lang="ts">
import { computed } from 'vue';
import { useSheidanStore } from '@sheidan/core';

// NoteList projects @sync state from the Pinia store only: it
// holds no authoritative data and reads no @server field
// (storageKey never reaches the hydrated state). Links use the
// canonical EntityID for the same reason — the server-only
// storageKey is not available client-side.
const store = useSheidanStore();

function asString(value: unknown): string {
  return typeof value === 'string' ? value : '';
}

const notes = computed(() =>
  Object.entries(store.entities)
    .map(([id, fields]) => ({
      id,
      title: asString(fields.title),
      body: asString(fields.body),
      updatedAt: asString(fields.updatedAt),
    }))
    .filter((note) => note.title !== '' || note.body !== '')
    .sort((a, b) => b.updatedAt.localeCompare(a.updatedAt)),
);
</script>

<style scoped>
.note-list {
  max-width: 42rem;
  margin: 0 auto;
  padding: 1rem;
}

.note-list ul {
  list-style: none;
  padding: 0;
}

.note-list li {
  margin-bottom: 1rem;
  border-bottom: 1px solid #ddd;
  padding-bottom: 0.75rem;
}

.note-list time {
  display: block;
  color: #666;
  font-size: 0.875rem;
}
</style>
