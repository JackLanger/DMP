package de.dmp.server.data;

import java.util.Locale;

public enum FileType {
  FILE,
  DIRECTORY,
  ARCHIVE;

  public static FileType parse(String value) {
	if (value == null || value.isBlank()) {
	  throw new IllegalArgumentException("Metadata fileType cannot be null or blank");
	}
	try {
	  return valueOf(value.toUpperCase(Locale.ROOT));
	} catch (IllegalArgumentException ex) {
	  throw new IllegalArgumentException("Metadata fileType must be FILE, DIRECTORY, or ARCHIVE", ex);
	}
  }

  @Override
  public String toString() {
	return name();
  }
}
