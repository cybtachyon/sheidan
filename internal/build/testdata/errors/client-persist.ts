import { Component, client } from '@sheidan/core';

@Component({ schemaVersion: 1 })
export class BadPersist {
  @client({ persist: true }) draft: string = '';
}
