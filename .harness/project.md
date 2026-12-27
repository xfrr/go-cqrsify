---
version: 1
rules:
  project.overview: { scope: engineering, strategy: merge }
  checks.lint: { scope: verification, strategy: merge }
---
# Project instructions

## project.overview

Lightweight, easy-to-use Go library designed to facilitate the implementation of software engineering principles such as Clean Architecture, Event-Sourcing, CQRS and Event-Driven.

## project.lint

Run `golangci-lint run --config .golangci.yml` (or `make lint`) on all affected Go modules after every code change, and resolve any reported lint issues within scope before completing the task.
