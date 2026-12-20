<template>
  <article class="note">
    <h2>{{ title }}</h2>
    <p>{{ body }}</p>
  </article>
</template>

<script setup lang="ts">
import { Component, sync, server, client } from '@sheidan/core';

@Component({ schemaVersion: 1 })
export class NoteCard {
  @sync({ persist: true }) title: string = '';
  @server internalTraceId: string = '';
  @client expanded: boolean = false;

  toggle() {
    client: {
      this.expanded = !this.expanded;
    }
    synced: {
      this.title = this.title.trim();
    }
  }
}
</script>

<style scoped>
.note { padding: 1rem; }
</style>
