package db

import "embed"

// Migrations SQLite 迁移文件（按文件名序执行，文件名即版本号）。
//
//go:embed migrations/*.sql
var Migrations embed.FS
