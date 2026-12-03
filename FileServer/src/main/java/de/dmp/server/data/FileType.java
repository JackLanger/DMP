package de.dmp.server.data;

import java.util.Locale;

public enum FileType {
  FILE,
  DIRECTORY,
  ARCHIVE;

  public static FileType parse(String value) {
    if (value == null || value.isBlank()) {
      throw new IllegalArgumentException("File type is required");
    }
    try {
      return valueOf(value.trim().toUpperCase(Locale.ROOT));
    } catch (IllegalArgumentException ex) {
      throw new IllegalArgumentException("Unsupported file type: " + value, ex);
    }
  }
}
