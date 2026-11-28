# Reading 4: a freeze stops admins, and 17:00 is open.
#
# Admins may deploy whenever there is no release freeze. Engineers may
# deploy Monday to Friday from 09:00 to 17:00, 17:00 included, when there is
# no freeze. Contractors may never deploy.

WEEKDAYS = ("Mon", "Tue", "Wed", "Thu", "Fri")

def allowed(x):
    if x["role"] == "admin":
        return not x["freeze"]
    if x["role"] == "engineer":
        in_hours = x["time"] >= "09:00" and x["time"] <= "17:00"
        return x["day"] in WEEKDAYS and not x["freeze"] and in_hours
    return False

def matches_reading(x, y):
    return y == allowed(x)
