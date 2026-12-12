-- Migration 054: Project guidelines
-- Free-text guidelines prepended (with the project description) to AI
-- image-edit prompts for assets in the project.

ALTER TABLE projects ADD COLUMN guidelines TEXT;
