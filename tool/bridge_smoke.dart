import 'package:material_ui/material_ui.dart';
import 'package:lantern_share/engine.dart';

void main() async {
  WidgetsFlutterBinding.ensureInitialized();
  final engine = Engine();
  await engine.start();
  runApp(
    MaterialApp(
      home: Scaffold(
        body: Center(
          child: Text(
            engine.error.isEmpty
                ? 'Android bridge OK  ${engine.id}'
                : engine.error,
          ),
        ),
      ),
    ),
  );
}
