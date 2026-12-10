export interface TextAreaCodec<T> {
  format: (value: T) => string;
  parse: (text: string) => T;
}
