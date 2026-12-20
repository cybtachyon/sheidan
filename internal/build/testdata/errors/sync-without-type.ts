import { Component, sync } from '@sheidan/core';

@Component({ schemaVersion: 1 })
export class Untyped {
  @sync({ persist: true }) value = 0;
}
